// Package reposerverextract - app-of-apps expansion.
//
// This file contains all logic for recursively discovering and rendering child
// Applications that appear in a parent application's rendered manifests
// (the "app-of-apps" pattern).  It is intentionally isolated so the feature
// can be removed cleanly in the future if it is no longer needed.
//
// The feature is only active when --traverse-app-of-apps is set.
package reposerverextract

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/dag-andersen/argocd-diff-preview/pkg/argoapplication"
	argocdPkg "github.com/dag-andersen/argocd-diff-preview/pkg/argocd"
	"github.com/dag-andersen/argocd-diff-preview/pkg/extract"
	"github.com/dag-andersen/argocd-diff-preview/pkg/git"
	"github.com/dag-andersen/argocd-diff-preview/pkg/reposerver"
)

// maxAppOfAppsDepth is the maximum recursion depth allowed when following
// child Applications discovered in rendered manifests (app-of-apps pattern).
// A depth of 0 means the seed apps themselves; depth 1 means their children,
// and so on. This prevents infinite loops in circular app-of-apps graphs.
const maxAppOfAppsDepth = 10

// workItem is a single unit of rendering work, carrying the app to render and
// how deep in the app-of-apps hierarchy it sits.
type workItem struct {
	app   argoapplication.ArgoResource
	depth int
}

// renderResult captures a single rendered application together with any child
// Application resources that were discovered in its manifests.
type renderResult struct {
	// src is the source ArgoResource that was rendered (or attempted). We keep
	// it so a failed render can still be turned into a Warning with accurate
	// name/path/branch fields when renderErrorsAsWarnings is enabled.
	src argoapplication.ArgoResource

	// extracted is the ExtractedApp for the rendered application. Its
	// Manifests slice already has Application resources stripped out.
	extracted extract.ExtractedApp

	// childApps are the ArgoResource values built from Application manifests
	// that were discovered inside the rendered output. They have been patched
	// and are ready to be enqueued for rendering.
	childApps []argoapplication.ArgoResource

	// depth is the depth of the app that produced this result, used to decide
	// whether to enqueue its children.
	depth int

	err error
}

// visitedKey returns a unique string key for an application, used to track
// which applications have already been rendered during app-of-apps expansion.
//
// The key is based on (namespace, name, branch, specHash) where specHash is a
// SHA-256 of the app's spec field. This handles two distinct scenarios:
//
//  1. Same k8s identity, same content - a child app discovered via traversal
//     that matches a top-level seed app (even if the seed's Id was deduplicated
//     from "root" to "root-1"). The namespace/name/branch/specHash will all
//     match, so it is correctly recognised as already-visited.
//
//  2. Same k8s identity, different content - two different files both define an
//     Application named "root" but with different spec.source.path. These must
//     be rendered separately; the differing specHash ensures they get distinct
//     keys.
func visitedKey(yaml *unstructured.Unstructured, branch git.BranchType) string {
	namespace := yaml.GetNamespace()
	name := yaml.GetName()

	// Hash the spec field so that two apps with the same namespace/name but
	// different source configurations are treated as distinct entries.
	// Fall back to an empty hash if spec is absent or cannot be marshalled.
	specHash := specHashOf(yaml)

	// Use \x00 (null byte) as separator: it cannot appear in Kubernetes
	// namespace or name values, so there is no risk of prefix collision.
	return namespace + "\x00" + name + "\x00" + string(branch) + "\x00" + specHash
}

// specHashOf returns a short hex-encoded SHA-256 hash of the "spec" field of
// the given unstructured object. If the spec is absent or cannot be marshalled
// to JSON, an empty string is returned (callers treat it as a valid hash).
func specHashOf(yaml *unstructured.Unstructured) string {
	if yaml == nil {
		return ""
	}
	spec, found, _ := unstructured.NestedMap(yaml.Object, "spec")
	if !found {
		return ""
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%x", sum[:8]) // 16 hex chars - enough for deduplication
}

// appHasPRRepoSource reports whether any of the app's sources point at the PR
// repo. It inspects both spec.source.repoURL (single-source) and every entry
// of spec.sources[*].repoURL (multi-source). Callers use it to decide whether
// a child app is safe to skip under lazy rendering: only apps whose sources
// are fully external to the PR repo are ever skipped.
//
// An empty prRepo short-circuits to false so the caller never accidentally
// classifies every app as "depends on the PR repo".
func appHasPRRepoSource(yaml *unstructured.Unstructured, prRepo string) bool {
	if yaml == nil || prRepo == "" {
		return false
	}
	if url, found, _ := unstructured.NestedString(yaml.Object, "spec", "source", "repoURL"); found && url != "" {
		if repoURLContains(url, prRepo) {
			return true
		}
	}
	// Multi-source apps: spec.sources is a list of maps, so NestedString with a
	// numeric path element does not work (it returns an accessor error). Walk
	// the slice and check each repoURL explicitly.
	if sources, found, _ := unstructured.NestedSlice(yaml.Object, "spec", "sources"); found {
		for _, raw := range sources {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			url, _ := m["repoURL"].(string)
			if url != "" && repoURLContains(url, prRepo) {
				return true
			}
		}
	}
	return false
}

// shouldSkipLazy decides whether a cross-branch pair of child apps can be
// skipped during app-of-apps traversal. Skip requires both:
//
//  1. Identical spec hashes on both branches — the child Application CRD
//     produced by live-apps is the same, so the rendered output can only
//     differ if one of its sources varies.
//  2. No source references the PR repo — if any source does, the live-apps
//     contents referenced through that source may have changed even when
//     the CRD itself is byte-identical.
//
// When either side is nil (one branch missing), we do not skip: the flush
// path renders added/deleted apps explicitly so reviewers see them.
func shouldSkipLazy(base, target *unstructured.Unstructured, prRepo string) bool {
	if base == nil || target == nil {
		return false
	}
	if specHashOf(base) != specHashOf(target) {
		return false
	}
	// Specs match means sources match, so checking one side is sufficient.
	return !appHasPRRepoSource(base, prRepo)
}

// pairKey is the buffer key used to pair a child app across branches during
// lazy rendering. Namespace, name, and depth uniquely identify a "slot" in
// the app-of-apps tree, so the same logical app on base and target ends up
// under the same key.
func pairKey(yaml *unstructured.Unstructured, depth int) string {
	if yaml == nil {
		return "\x00\x00" + strconv.Itoa(depth)
	}
	return yaml.GetNamespace() + "\x00" + yaml.GetName() + "\x00" + strconv.Itoa(depth)
}

// RenderApplicationsFromBothBranchesWithAppOfApps is like
// RenderApplicationsFromBothBranches but additionally discovers and renders
// child Applications found in rendered manifests (the app-of-apps pattern).
//
// When a rendered app's manifests contain argoproj.io/Application resources,
// those children are patched and enqueued for rendering recursively — up to
// maxAppOfAppsDepth levels deep. Child Application YAML manifests are excluded
// from the parent's diff output; each child gets its own ExtractedApp entry.
//
// A visited set prevents re-rendering the same app twice, guarding against
// cycles (A→B→A) and diamond dependencies (A→C, B→C).
//
// Child apps are filtered by Selector, FilesChanged (via watch-pattern annotations),
// IgnoreInvalidWatchPattern, and WatchIfNoWatchPatternFound — the same as top-level
// apps. FileRegex is excluded because it filters by physical file path, and child
// apps have no file path (their FileName is a breadcrumb like "parent: <name>").
func RenderApplicationsFromBothBranchesWithAppOfApps(
	argocd *argocdPkg.ArgoCDInstallation,
	baseBranch *git.Branch,
	targetBranch *git.Branch,
	timeout uint64,
	maxConcurrency uint,
	baseApps []argoapplication.ArgoResource,
	targetApps []argoapplication.ArgoResource,
	prRepo string,
	appSelectionOptions argoapplication.ApplicationSelectionOptions,
	tempFolder string,
	renderErrorsAsWarnings bool,
) ([]extract.ExtractedApp, []extract.ExtractedApp, []extract.Warning, time.Duration, error) {
	startTime := time.Now()

	branchFolderByType := map[git.BranchType]string{
		git.Base:   baseBranch.FolderName(),
		git.Target: targetBranch.FolderName(),
	}

	branchByType := map[git.BranchType]*git.Branch{
		git.Base:   baseBranch,
		git.Target: targetBranch,
	}

	log.Info().Msgf("📌 Final number of Applications planned to be rendered via repo server: [Base: %d], [Target: %d]",
		len(baseApps), len(targetApps))

	if err := extract.VerifyNoApplicationSets(baseApps); err != nil {
		return nil, nil, nil, time.Since(startTime), err
	}

	if err := extract.VerifyNoApplicationSets(targetApps); err != nil {
		return nil, nil, nil, time.Since(startTime), err
	}

	namespacedScopedResources, err := argocd.K8sClient.GetListOfNamespacedScopedResources()
	if err != nil {
		return nil, nil, nil, time.Since(startTime), fmt.Errorf("failed to get list of namespaced scoped resources: %w", err)
	}

	// Collect all unique repository URLs referenced by the Applications so that
	// FetchRepoCreds can enrich them with credentials from repo-creds templates.
	appRepoURLs := collectRepoURLs(baseApps, targetApps)

	// Fetch all repository credentials from the cluster once, upfront.
	// The repo server has no access to Kubernetes secrets - credentials must be
	// provided by the caller in every ManifestRequest. We mirror what the
	// ArgoCD app controller does in controller/state.go before calling the repo server.
	creds, err := FetchRepoCreds(context.Background(), argocd.K8sClient, argocd.Namespace, appRepoURLs)
	if err != nil {
		return nil, nil, nil, time.Since(startTime), fmt.Errorf("failed to fetch repository credentials: %w", err)
	}

	// Create a single repo server client shared across all goroutines.
	// EnsurePortForward is idempotent and mutex-protected inside the client.
	repoClient := reposerver.NewClient(argocd.K8sClient, argocd.Namespace)
	defer repoClient.Cleanup()

	if err := repoClient.EnsurePortForward(); err != nil {
		return nil, nil, nil, time.Since(startTime), fmt.Errorf("failed to set up port forward to repo server: %w", err)
	}

	log.Info().Msgf("🤖 Rendering Applications via repo server with app-of-apps traversal (timeout in %d seconds)", timeout)

	remainingTime := func() int {
		return max(0, int(timeout)-int(time.Since(startTime).Seconds()))
	}

	// ── Single-pool expansion ────────────────────────────────────────────────
	// All apps (seed + discovered children) go through the same worker pool.
	// A pending counter tracks how many items are in-flight or queued; when it
	// reaches zero every goroutine has finished and all results are collected.
	// A visited set (mutex-protected) prevents re-rendering the same app twice.

	var (
		extractedBaseApps   []extract.ExtractedApp
		extractedTargetApps []extract.ExtractedApp
		warnings            []extract.Warning
		renderedApps        atomic.Int32
		pending             atomic.Int32
		firstError          error
		visitedMu           sync.Mutex
	)

	visited := make(map[string]bool)

	semSize := int(maxConcurrency)
	if semSize == 0 {
		semSize = 1
	}
	sem := make(chan struct{}, semSize)

	// work is a buffered channel; workers send newly discovered children back
	// onto it. We size it generously so senders are never blocked.
	work := make(chan workItem, 1024)
	results := make(chan renderResult, 1024)

	// enqueue increments pending before sending so the counter is always >=
	// actual in-flight count.
	enqueue := func(app argoapplication.ArgoResource, depth int) {
		pending.Add(1)
		work <- workItem{app: app, depth: depth}
	}

	// Seed the queue with the initial base + target apps (depth 0).
	visitedMu.Lock()
	for _, app := range append(baseApps, targetApps...) {
		visited[visitedKey(app.Yaml, app.Branch)] = true
		enqueue(app, 0)
	}
	visitedMu.Unlock()

	progressDone := make(chan bool)
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				log.Info().Msgf("🤖 Rendered %d applications via repo server so far (timeout in %d seconds)",
					renderedApps.Load(), remainingTime())
			case <-progressDone:
				return
			}
		}
	}()

	// ── Lazy rendering: skip unchanged child apps ────────────────────────
	// Children whose spec is identical on both branches AND whose sources do
	// not reference the PR repo cannot produce different rendered output, so
	// they are paired across branches and skipped. Children that reference
	// the PR repo (as a single source or any entry of a multi-source app)
	// are always rendered because the files live-apps feeds them may have
	// changed even when the Application CRD itself is byte-identical.
	//
	// Pairing applies at every depth, not just the depth-1 children of seed
	// apps: if a depth-1 parent renders on both branches and produces two
	// grandchildren whose specs match and whose sources are external, the
	// grandchildren are also skipped.
	//
	// Two buffers (one per branch) eliminate the same-branch collision that
	// could otherwise drop a buffered entry silently when two children share
	// a (namespace, name, depth) tuple on the same branch.
	var skippedChildren atomic.Int32

	type bufferedChild struct {
		app   argoapplication.ArgoResource
		depth int
	}
	baseBuffer := make(map[string]*bufferedChild)
	targetBuffer := make(map[string]*bufferedChild)

	// enqueueChildren is the shared logic for enqueuing child apps from a result.
	enqueueChildren := func(r renderResult) {
		if r.depth >= maxAppOfAppsDepth {
			if len(r.childApps) > 0 {
				log.Warn().Msgf("⚠️ App-of-apps depth limit (%d) reached; not enqueuing %d child(ren) of %s",
					maxAppOfAppsDepth, len(r.childApps), r.extracted.Name)
			}
			return
		}
		childSelectionOptions := argoapplication.ApplicationSelectionOptions{
			Selector:                   appSelectionOptions.Selector,
			FilesChanged:               appSelectionOptions.FilesChanged,
			IgnoreInvalidWatchPattern:  appSelectionOptions.IgnoreInvalidWatchPattern,
			WatchIfNoWatchPatternFound: appSelectionOptions.WatchIfNoWatchPatternFound,
		}
		selection := argoapplication.ApplicationSelection(r.childApps, childSelectionOptions)
		for _, skipped := range selection.SkippedApps {
			log.Debug().Str("App", skipped.GetLongName()).Msg("Skipping child Application excluded by ApplicationSelectionOptions")
		}
		visitedMu.Lock()
		for _, child := range selection.SelectedApps {
			key := visitedKey(child.Yaml, child.Branch)
			if visited[key] {
				log.Debug().Str("App", child.GetLongName()).Msg("Skipping already-visited child Application")
				continue
			}
			visited[key] = true

			childDepth := r.depth + 1
			bufKey := pairKey(child.Yaml, childDepth)

			var ownBuffer, oppositeBuffer map[string]*bufferedChild
			switch child.Branch {
			case git.Base:
				ownBuffer, oppositeBuffer = baseBuffer, targetBuffer
			case git.Target:
				ownBuffer, oppositeBuffer = targetBuffer, baseBuffer
			default:
				// Unknown branch type: render defensively rather than drop.
				enqueue(child, childDepth)
				continue
			}

			if prev, ok := oppositeBuffer[bufKey]; ok {
				delete(oppositeBuffer, bufKey)
				if shouldSkipLazy(prev.app.Yaml, child.Yaml, prRepo) {
					skippedChildren.Add(2)
					log.Debug().Str("App", child.Name).Int("depth", childDepth).
						Msg("⏭️  Skipping child app — identical spec on both branches, no PR-repo source")
					continue
				}
				enqueue(prev.app, prev.depth)
				enqueue(child, childDepth)
				continue
			}

			// Same-branch collision on (namespace, name, depth) cannot happen in
			// Kubernetes — two Applications cannot share a name within a
			// namespace. If it ever does (e.g. a bug upstream), render both
			// rather than drop the earlier one on the floor.
			if prev, ok := ownBuffer[bufKey]; ok {
				log.Warn().Str("App", child.Name).Int("depth", childDepth).
					Msg("Same-branch duplicate child app buffered; rendering both")
				delete(ownBuffer, bufKey)
				enqueue(prev.app, prev.depth)
				enqueue(child, childDepth)
				continue
			}
			ownBuffer[bufKey] = &bufferedChild{app: child, depth: childDepth}
		}
		visitedMu.Unlock()
	}

	// Single collector goroutine: reads results, collects extracted apps, and
	// enqueues newly discovered children back onto the work channel.
	//
	// INVARIANT: This is the only goroutine that decrements or reads `pending`.
	// The enqueue helper (which increments pending) is only called from this
	// goroutine (for child apps) or from the main goroutine during seeding
	// (which completes before any results are processed). Because decrement
	// and zero-check both happen here, there is no TOCTOU race: when
	// pending.Load() == 0 it truly means no items are queued or in-flight.
	collectorDone := make(chan struct{})
	go func() {
		defer close(collectorDone)
		for r := range results {
			if r.err != nil {
				if renderErrorsAsWarnings {
					warnings = append(warnings, extract.Warning{
						AppId:      r.src.Id,
						AppName:    r.src.Name,
						SourcePath: r.src.FileName,
						Branch:     r.src.Branch,
						Message:    r.err.Error(),
					})
					log.Warn().Err(r.err).Str("App", r.src.GetLongName()).Msg("⚠️ Treating application render failure as warning")
				} else {
					if firstError == nil {
						firstError = r.err
					}
					log.Error().Err(r.err).Msg("❌ Failed to render application via repo server:")
				}
			} else {
				switch r.extracted.Branch {
				case git.Base:
					extractedBaseApps = append(extractedBaseApps, r.extracted)
				case git.Target:
					extractedTargetApps = append(extractedTargetApps, r.extracted)
				default:
					if firstError == nil {
						firstError = fmt.Errorf("unknown branch type: '%s'", r.extracted.Branch)
					}
				}

				enqueueChildren(r)
			}

			// Decrement pending for both success and error paths.
			// When all pending work is done, flush buffered children and close work.
			pending.Add(-1)
			if pending.Load() == 0 {
				// Flush any unpaired children (app only on one branch = added/deleted).
				for key, buf := range baseBuffer {
					log.Debug().Str("App", buf.app.Name).Int("depth", buf.depth).Msg("Flushing unpaired child app (base only)")
					enqueue(buf.app, buf.depth)
					delete(baseBuffer, key)
				}
				for key, buf := range targetBuffer {
					log.Debug().Str("App", buf.app.Name).Int("depth", buf.depth).Msg("Flushing unpaired child app (target only)")
					enqueue(buf.app, buf.depth)
					delete(targetBuffer, key)
				}
				if pending.Load() == 0 {
					close(work)
				}
			}
		}

		if s := skippedChildren.Load(); s > 0 {
			log.Info().Msgf("⏭️  Lazy rendering skipped %d child app renders (identical spec, external repo)", s)
		}
	}()

	// Workers: pull from work channel, render, send result.
	var wg sync.WaitGroup
	for item := range work {
		sem <- struct{}{}
		wg.Add(1)
		go func(item workItem) {
			defer wg.Done()
			defer func() { <-sem }()

			if remainingTime() <= 0 {
				results <- renderResult{src: item.app, depth: item.depth, err: fmt.Errorf("timeout reached before starting to render application: %s", item.app.GetLongName())}
				return
			}

			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(remainingTime())*time.Second)
			defer cancel()

			manifests, childApps, err := renderAppWithChildDiscovery(ctx, repoClient, argocd, item.app, branchFolderByType, branchByType, namespacedScopedResources, creds, prRepo, argocd.Namespace, tempFolder, item.depth)
			if err != nil {
				results <- renderResult{src: item.app, depth: item.depth, err: fmt.Errorf("failed to render app %s: %w", item.app.GetLongName(), err)}
				return
			}

			renderedApps.Add(1)
			extracted := extract.CreateExtractedApp(item.app.Id, item.app.Name, item.app.FileName, manifests, item.app.Branch)
			// Carry the structured parent link (empty for roots) so the JSON
			// output can rebuild the app-of-apps tree without parsing FileName.
			extracted.ParentName = item.app.ParentName
			results <- renderResult{
				src:       item.app,
				extracted: extracted,
				childApps: childApps,
				depth:     item.depth,
			}
		}(item)
	}

	// All work items have been dequeued. Wait for in-flight workers to finish
	// sending their results before closing the results channel.
	wg.Wait()
	close(results)
	<-collectorDone

	close(progressDone)

	if firstError != nil {
		return nil, nil, warnings, time.Since(startTime), firstError
	}

	duration := time.Since(startTime)
	log.Info().Msgf("🎉 Rendered all %d applications via repo server in %s",
		renderedApps.Load(), duration.Round(time.Second))
	log.Info().Msgf("🤖 Got %d resources from %s-branch and %d from %s-branch via repo server",
		len(extractedBaseApps), git.Base, len(extractedTargetApps), git.Target)

	return extractedBaseApps, extractedTargetApps, warnings, time.Since(startTime), nil
}

// newChildApp builds and patches the ArgoResource for a child Application
// discovered in parent's rendered manifests (directly, or generated by a child
// ApplicationSet). breadcrumb becomes FileName, which diff.md shows as the
// source path ("parent: <name>"). ParentName carries the same link as a
// structured field; for ApplicationSet-generated apps the parent is the
// Application that rendered the ApplicationSet, not the ApplicationSet.
func newChildApp(
	doc *unstructured.Unstructured,
	name string,
	parent argoapplication.ArgoResource,
	breadcrumb string,
	argocdNamespace string,
	branch *git.Branch,
	prRepo string,
) (*argoapplication.ArgoResource, error) {
	resource := argoapplication.NewArgoResource(doc, argoapplication.Application, name, name, breadcrumb, parent.Branch)
	child, err := argoapplication.PatchApplication(argocdNamespace, *resource, branch, prRepo, nil)
	if err != nil {
		return nil, err
	}
	child.ParentName = parent.Name
	return child, nil
}

// renderAppWithChildDiscovery renders a single application and returns:
//
//  1. All rendered manifests to include in the diff (returned as the first
//     value). This is the original allManifests slice returned by the repo
//     server, including Application/ApplicationSet objects as-is so that
//     changes to those objects (e.g. annotation changes) are visible in the
//     diff output.
//
//  2. Child ArgoResource values to enqueue for recursive rendering (returned as
//     the second value). Application resources are deep-copied, patched, and
//     enqueued directly. ApplicationSet resources are deep-copied, patched, and
//     then expanded into their generated Applications via
//     argocd.AppsetGenerateWithRetry. In both cases the deep copy ensures
//     PatchApplication does not mutate the originals in allManifests.
//
// A visited set in the caller prevents re-rendering the same child twice.
func renderAppWithChildDiscovery(
	ctx context.Context,
	repoClient *reposerver.Client,
	argocd *argocdPkg.ArgoCDInstallation,
	app argoapplication.ArgoResource,
	branchFolderByType map[git.BranchType]string,
	branchByType map[git.BranchType]*git.Branch,
	namespacedScopedResources map[schema.GroupKind]bool,
	creds *RepoCreds,
	prRepo string,
	argocdNamespace string,
	tempFolder string,
	depth int,
) ([]unstructured.Unstructured, []argoapplication.ArgoResource, error) {
	allManifests, err := renderApp(ctx, repoClient, app, branchFolderByType, namespacedScopedResources, creds, prRepo)
	if err != nil {
		return nil, nil, err
	}

	// Discover child Application/ApplicationSet resources in the rendered manifests.
	// Non-argoproj.io resources are left untouched in allManifests.
	// For Application/ApplicationSet entries we deep-copy the slot in allManifests
	// so the diff sees the original unmodified YAML, then use the original m freely
	// for patching (PatchApplication mutates the Yaml pointer in-place).
	var childApps []argoapplication.ArgoResource

	for _, m := range allManifests {
		if !strings.HasPrefix(m.GetAPIVersion(), "argoproj.io/") {
			continue
		}

		switch m.GetKind() {
		case "Application":
			name := m.GetName()
			if name == "" {
				log.Warn().Str("parentApp", app.Name).Msg("⚠️ Discovered child Application has no name; skipping child rendering")
				continue
			}
			fileName := fmt.Sprintf("parent: %s", app.Name)
			// Deep copy so PatchApplication mutates the copy, leaving m in
			// allManifests (the diff) untouched.
			child, err := newChildApp(m.DeepCopy(), name, app, fileName, argocdNamespace, branchByType[app.Branch], prRepo)
			if err != nil {
				log.Warn().Err(err).
					Str("parentApp", app.Name).
					Str("childName", name).
					Msg("⚠️ Could not patch child Application; skipping child rendering")
				continue
			}
			childApps = append(childApps, *child)
			log.Debug().
				Str("parentApp", app.Name).
				Str("childApp", child.GetLongName()).
				Msg("Discovered child Application via app-of-apps pattern")

		case "ApplicationSet":
			appSetName := m.GetName()
			log.Info().
				Str("parentApp", app.Name).
				Str("appSet", appSetName).
				Msgf("🔍 Discovered child ApplicationSet in rendered manifests; expanding to Applications")

			appSetTempFolder := fmt.Sprintf("%s/appsets/depth-%d", tempFolder, depth)
			branch := branchByType[app.Branch]

			// Patch before sending to the API. This strips spec.template.metadata.namespace
			// (e.g. "argocd") which ArgoCD's /api/v1/applicationsets/generate endpoint rejects.
			// Deep copy so PatchApplication mutates the copy, leaving m in
			// allManifests (the diff) untouched.
			appSetResource := argoapplication.NewArgoResource(m.DeepCopy(), argoapplication.ApplicationSet, appSetName, appSetName, app.FileName, app.Branch)
			patchedAppSet, err := argoapplication.PatchApplication(argocdNamespace, *appSetResource, branch, prRepo, nil)
			if err != nil {
				log.Warn().Err(err).
					Str("parentApp", app.Name).
					Str("appSet", appSetName).
					Msg("⚠️ Failed to patch child ApplicationSet before expansion; skipping expansion")
				continue
			}

			generatedManifests, err := argocd.AppsetGenerateWithRetry(patchedAppSet.Yaml, appSetTempFolder, 5)
			if err != nil {
				log.Warn().Err(err).
					Str("parentApp", app.Name).
					Str("appSet", appSetName).
					Msg("⚠️ Could not expand child ApplicationSet; skipping expansion")
				continue
			}

			breadcrumb := fmt.Sprintf("parent: %s (appset: %s)", app.Name, appSetName)
			for _, genDoc := range generatedManifests {
				if genDoc.GetKind() != "Application" {
					log.Warn().
						Str("appSet", appSetName).
						Str("kind", genDoc.GetKind()).
						Msg("⚠️ ApplicationSet generated unexpected non-Application resource; skipping")
					continue
				}
				name := genDoc.GetName()
				if name == "" {
					log.Warn().Str("appSet", appSetName).Msg("⚠️ ApplicationSet-generated Application has no name; skipping")
					continue
				}
				child, err := newChildApp(&genDoc, name, app, breadcrumb, argocdNamespace, branch, prRepo)
				if err != nil {
					log.Warn().Err(err).
						Str("parentApp", app.Name).
						Str("appSet", appSetName).
						Msg("⚠️ Could not patch ApplicationSet-generated Application; skipping")
					continue
				}
				childApps = append(childApps, *child)
				log.Debug().
					Str("parentApp", app.Name).
					Str("appSet", appSetName).
					Str("childApp", child.GetLongName()).
					Msg("Discovered child Application via ApplicationSet expansion")
			}
		}
	}

	if len(childApps) > 0 {
		log.Info().
			Str("parentApp", app.Name).
			Msgf("🔍 Discovered %d child Application(s) in rendered manifests", len(childApps))
	}

	return allManifests, childApps, nil
}
