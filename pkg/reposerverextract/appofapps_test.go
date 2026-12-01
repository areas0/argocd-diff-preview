package reposerverextract

// Tests for the app-of-apps expansion logic in appofapps.go.
//
// RenderApplicationsFromBothBranchesWithAppOfApps requires a live Argo CD repo
// server and is covered by integration tests. This file focuses on the pure
// helper functions that can be exercised without any network or cluster:
//
//   - visitedKey – produces a unique deduplication key.
//   - specHashOf  – stable content hash of the spec field.
//
// Patching logic for discovered child Applications and ApplicationSets is
// delegated entirely to argoapplication.PatchApplication, which is tested in
// pkg/argoapplication.

import (
	"testing"

	"github.com/dag-andersen/argocd-diff-preview/pkg/argoapplication"
	"github.com/dag-andersen/argocd-diff-preview/pkg/git"
	"github.com/stretchr/testify/assert"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// makeUnstructuredApp builds a minimal *unstructured.Unstructured representing
// an ArgoCD Application with the given namespace, name, and spec fields. It is
// used to construct test inputs for visitedKey and specHashOf.
func makeUnstructuredApp(namespace, name string, spec map[string]any) *unstructured.Unstructured {
	obj := map[string]any{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Application",
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
		},
	}
	if spec != nil {
		obj["spec"] = spec
	}
	return &unstructured.Unstructured{Object: obj}
}

func specA() map[string]any {
	return map[string]any{
		"source": map[string]any{
			"repoURL":        "https://github.com/example/repo",
			"path":           "apps/path-a",
			"targetRevision": "main",
		},
	}
}

func specB() map[string]any {
	return map[string]any{
		"source": map[string]any{
			"repoURL":        "https://github.com/example/repo",
			"path":           "apps/path-b",
			"targetRevision": "main",
		},
	}
}

// ── visitedKey ────────────────────────────────────────────────────────────────

func TestVisitedKey_Format(t *testing.T) {
	app := makeUnstructuredApp("argocd", "my-app", specA())
	key := visitedKey(app, git.Base)
	assert.Contains(t, key, "argocd", "key must contain the namespace")
	assert.Contains(t, key, "my-app", "key must contain the app name")
	assert.Contains(t, key, string(git.Base), "key must contain the branch type")
}

func TestVisitedKey_DifferentNames(t *testing.T) {
	key1 := visitedKey(makeUnstructuredApp("argocd", "app-a", specA()), git.Base)
	key2 := visitedKey(makeUnstructuredApp("argocd", "app-b", specA()), git.Base)
	assert.NotEqual(t, key1, key2,
		"different app names in the same namespace and branch must produce different keys")
}

func TestVisitedKey_DifferentNamespaces(t *testing.T) {
	key1 := visitedKey(makeUnstructuredApp("argocd", "my-app", specA()), git.Base)
	key2 := visitedKey(makeUnstructuredApp("other", "my-app", specA()), git.Base)
	assert.NotEqual(t, key1, key2,
		"same app name in different namespaces must produce different keys")
}

func TestVisitedKey_DifferentBranches(t *testing.T) {
	key1 := visitedKey(makeUnstructuredApp("argocd", "my-app", specA()), git.Base)
	key2 := visitedKey(makeUnstructuredApp("argocd", "my-app", specA()), git.Target)
	assert.NotEqual(t, key1, key2,
		"same app in different branches must produce different keys")
}

func TestVisitedKey_Deterministic(t *testing.T) {
	key1 := visitedKey(makeUnstructuredApp("argocd", "my-app", specA()), git.Base)
	key2 := visitedKey(makeUnstructuredApp("argocd", "my-app", specA()), git.Base)
	assert.Equal(t, key1, key2, "visitedKey must be deterministic")
}

// TestVisitedKey_NoPrefixCollision guards against naive concatenation bugs where
// two different (namespace, name) pairs produce the same key if no separator is used.
func TestVisitedKey_NoPrefixCollision(t *testing.T) {
	// namespace="argo-cd", name="app" must not equal namespace="argo", name="cd-app"
	key1 := visitedKey(makeUnstructuredApp("argo-cd", "app", specA()), git.Base)
	key2 := visitedKey(makeUnstructuredApp("argo", "cd-app", specA()), git.Base)
	assert.NotEqual(t, key1, key2,
		"visitedKey must use separators that prevent prefix collisions between namespace and name")
}

// TestVisitedKey_SameKubernetesIdentity verifies that two apps with identical
// namespace/name/branch/spec produce the same key regardless of their
// deduplicated Id. This is the core property that prevents the triple-root
// duplicate bug: a child app discovered via traversal is recognised as
// already-visited even when the same seed app had its Id renamed (e.g.
// "root" -> "root-1").
func TestVisitedKey_SameKubernetesIdentity(t *testing.T) {
	key1 := visitedKey(makeUnstructuredApp("argocd", "root", specA()), git.Target)
	key2 := visitedKey(makeUnstructuredApp("argocd", "root", specA()), git.Target)
	assert.Equal(t, key1, key2,
		"apps with the same namespace/name/branch/spec must share a visited key even if their Ids differ")
}

// TestVisitedKey_SameNameDifferentSpec is the core test for the new behaviour:
// two apps with the same namespace and name but different spec content must
// produce different visited keys so that both get rendered.
func TestVisitedKey_SameNameDifferentSpec(t *testing.T) {
	key1 := visitedKey(makeUnstructuredApp("argocd", "root", specA()), git.Base)
	key2 := visitedKey(makeUnstructuredApp("argocd", "root", specB()), git.Base)
	assert.NotEqual(t, key1, key2,
		"apps with the same namespace/name/branch but different spec must have different visited keys")
}

// ── specHashOf ────────────────────────────────────────────────────────────────

func TestSpecHashOf_Deterministic(t *testing.T) {
	app := makeUnstructuredApp("argocd", "my-app", specA())
	assert.Equal(t, specHashOf(app), specHashOf(app), "specHashOf must be deterministic")
}

func TestSpecHashOf_DifferentSpec(t *testing.T) {
	appA := makeUnstructuredApp("argocd", "my-app", specA())
	appB := makeUnstructuredApp("argocd", "my-app", specB())
	assert.NotEqual(t, specHashOf(appA), specHashOf(appB),
		"different spec fields must produce different hashes")
}

func TestSpecHashOf_SameSpec(t *testing.T) {
	appA := makeUnstructuredApp("argocd", "my-app", specA())
	appB := makeUnstructuredApp("other-ns", "other-name", specA())
	assert.Equal(t, specHashOf(appA), specHashOf(appB),
		"identical spec fields must produce the same hash regardless of namespace/name")
}

func TestSpecHashOf_NoSpec(t *testing.T) {
	app := makeUnstructuredApp("argocd", "my-app", nil)
	// Should not panic and should return a consistent (empty) value.
	hash1 := specHashOf(app)
	hash2 := specHashOf(app)
	assert.Equal(t, hash1, hash2, "specHashOf with no spec must be deterministic")
}

func TestSpecHashOf_NilYaml(t *testing.T) {
	// Should not panic.
	assert.NotPanics(t, func() { specHashOf(nil) })
}

// ── appHasPRRepoSource ────────────────────────────────────────────────────────

// singleSource builds an Application with a single spec.source.
func singleSource(repoURL string) *unstructured.Unstructured {
	return makeUnstructuredApp("argocd", "app", map[string]any{
		"source": map[string]any{
			"repoURL":        repoURL,
			"path":           "some/path",
			"targetRevision": "main",
		},
	})
}

// multiSource builds an Application with a list of spec.sources entries.
func multiSource(repoURLs ...string) *unstructured.Unstructured {
	sources := make([]any, 0, len(repoURLs))
	for _, u := range repoURLs {
		sources = append(sources, map[string]any{
			"repoURL":        u,
			"path":           "some/path",
			"targetRevision": "main",
		})
	}
	return makeUnstructuredApp("argocd", "app", map[string]any{
		"sources": sources,
	})
}

func TestAppHasPRRepoSource_Nil(t *testing.T) {
	assert.False(t, appHasPRRepoSource(nil, "padoa/live-apps"),
		"nil yaml must never match")
}

func TestAppHasPRRepoSource_EmptyPRRepo(t *testing.T) {
	// Empty prRepo is a caller bug; short-circuit to false rather than match
	// every app via strings.Contains(x, "") == true.
	assert.False(t, appHasPRRepoSource(singleSource("https://github.com/padoa/live-apps.git"), ""),
		"empty prRepo must short-circuit to false")
}

func TestAppHasPRRepoSource_SingleSource_Match(t *testing.T) {
	assert.True(t, appHasPRRepoSource(singleSource("https://github.com/padoa/live-apps.git"), "padoa/live-apps"),
		"single-source app whose repoURL matches the PR repo must be detected")
}

func TestAppHasPRRepoSource_SingleSource_NoMatch(t *testing.T) {
	assert.False(t, appHasPRRepoSource(singleSource("https://github.com/padoa/padoa-helm-repo.git"), "padoa/live-apps"),
		"single-source app pointing to another repo must not match")
}

func TestAppHasPRRepoSource_MultiSource_OneMatch(t *testing.T) {
	// Common live-apps pattern: chart from padoa-charts + values from live-apps.
	yaml := multiSource(
		"https://github.com/padoa/padoa-charts.git",
		"https://github.com/padoa/live-apps.git",
	)
	assert.True(t, appHasPRRepoSource(yaml, "padoa/live-apps"),
		"multi-source app with one PR-repo source must be detected — regression guard for the NestedString(sources,0,...) bug")
}

func TestAppHasPRRepoSource_MultiSource_NoMatch(t *testing.T) {
	yaml := multiSource(
		"https://github.com/padoa/padoa-charts.git",
		"https://github.com/padoa/padoa-helm-repo.git",
	)
	assert.False(t, appHasPRRepoSource(yaml, "padoa/live-apps"),
		"multi-source app with no PR-repo source must not match")
}

func TestAppHasPRRepoSource_NoSource(t *testing.T) {
	yaml := makeUnstructuredApp("argocd", "app", map[string]any{
		"project": "default", // spec exists but no source/sources
	})
	assert.False(t, appHasPRRepoSource(yaml, "padoa/live-apps"),
		"app with neither source nor sources must not match")
}

func TestAppHasPRRepoSource_URLShortForm(t *testing.T) {
	// The --repo flag is often a short "org/repo" slug; repoURLContains
	// normalises both sides so a full URL source still matches.
	yaml := singleSource("git@github.com:padoa/live-apps.git")
	assert.True(t, appHasPRRepoSource(yaml, "padoa/live-apps"),
		"ssh-form URL must match short-form PR repo slug")
}

// ── shouldSkipLazy ────────────────────────────────────────────────────────────

func TestShouldSkipLazy_NilInputs(t *testing.T) {
	a := singleSource("https://github.com/padoa/padoa-helm-repo.git")
	assert.False(t, shouldSkipLazy(nil, a, "padoa/live-apps"),
		"nil base must not skip (treat as unpaired → render)")
	assert.False(t, shouldSkipLazy(a, nil, "padoa/live-apps"),
		"nil target must not skip (treat as unpaired → render)")
}

func TestShouldSkipLazy_SameSpecExternal(t *testing.T) {
	a := singleSource("https://github.com/padoa/padoa-helm-repo.git")
	b := singleSource("https://github.com/padoa/padoa-helm-repo.git")
	assert.True(t, shouldSkipLazy(a, b, "padoa/live-apps"),
		"identical specs + fully external source → skip")
}

func TestShouldSkipLazy_SameSpecTouchesPRRepo(t *testing.T) {
	a := multiSource(
		"https://github.com/padoa/padoa-charts.git",
		"https://github.com/padoa/live-apps.git",
	)
	b := multiSource(
		"https://github.com/padoa/padoa-charts.git",
		"https://github.com/padoa/live-apps.git",
	)
	assert.False(t, shouldSkipLazy(a, b, "padoa/live-apps"),
		"identical specs but one source references the PR repo → must render (values may have changed)")
}

func TestShouldSkipLazy_DifferentSpecs(t *testing.T) {
	a := singleSource("https://github.com/padoa/padoa-helm-repo.git")
	b := singleSource("https://github.com/padoa/padoa-charts.git")
	assert.False(t, shouldSkipLazy(a, b, "padoa/live-apps"),
		"different repoURLs → different spec hashes → must render")
}

func TestShouldSkipLazy_SameSpecValuesFileChanged(t *testing.T) {
	// If only spec.source.helm.valueFiles differs, specHash changes too —
	// confirming that live-apps-driven spec variations always trigger render.
	makeA := func() *unstructured.Unstructured {
		return makeUnstructuredApp("argocd", "app", map[string]any{
			"source": map[string]any{
				"repoURL":        "https://github.com/padoa/padoa-helm-repo.git",
				"path":           "charts/medical",
				"targetRevision": "main",
				"helm": map[string]any{
					"valueFiles": []any{"values.prod-1.yaml"},
				},
			},
		})
	}
	makeB := func() *unstructured.Unstructured {
		return makeUnstructuredApp("argocd", "app", map[string]any{
			"source": map[string]any{
				"repoURL":        "https://github.com/padoa/padoa-helm-repo.git",
				"path":           "charts/medical",
				"targetRevision": "main",
				"helm": map[string]any{
					"valueFiles": []any{"values.prod-2.yaml"}, // different file
				},
			},
		})
	}
	assert.False(t, shouldSkipLazy(makeA(), makeB(), "padoa/live-apps"),
		"differing valueFiles change specHash → must render even for external source")
}

// ── pairKey ───────────────────────────────────────────────────────────────────

func TestPairKey_SameIdentity(t *testing.T) {
	a := makeUnstructuredApp("argocd", "root", specA())
	b := makeUnstructuredApp("argocd", "root", specA())
	assert.Equal(t, pairKey(a, 1), pairKey(b, 1),
		"same (namespace, name, depth) must produce the same key — that's how pairs are matched across branches")
}

func TestPairKey_DifferentNamespaces(t *testing.T) {
	a := makeUnstructuredApp("argocd", "root", specA())
	b := makeUnstructuredApp("other", "root", specA())
	assert.NotEqual(t, pairKey(a, 1), pairKey(b, 1),
		"pairKey must differentiate by namespace")
}

func TestPairKey_DifferentDepths(t *testing.T) {
	a := makeUnstructuredApp("argocd", "root", specA())
	assert.NotEqual(t, pairKey(a, 1), pairKey(a, 2),
		"pairKey must differentiate by depth — otherwise same-named apps at different levels incorrectly pair")
}

func TestPairKey_PrefixCollisionGuard(t *testing.T) {
	a := makeUnstructuredApp("argo-cd", "app", specA())
	b := makeUnstructuredApp("argo", "cd-app", specA())
	assert.NotEqual(t, pairKey(a, 1), pairKey(b, 1),
		"pairKey must use a separator that prevents prefix collisions between namespace and name")
}

func TestPairKey_Nil(t *testing.T) {
	// Must not panic on nil input.
	assert.NotPanics(t, func() { pairKey(nil, 1) })
}

// TestNewChildApp_SetsParentNameAndKeepsBreadcrumb checks the structured
// parent link on both child kinds while FileName keeps the exact breadcrumb
// diff.md prints as the source path.
func TestNewChildApp_SetsParentNameAndKeepsBreadcrumb(t *testing.T) {
	parent := argoapplication.ArgoResource{Name: "root", Branch: git.Target, FileName: "clusters/root.yaml"}
	branch := git.NewBranch("pr", git.Target)

	cases := []struct {
		name       string
		breadcrumb string
	}{
		{"application child", "parent: root"},
		{"applicationset-generated child", "parent: root (appset: my-set)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			child, err := newChildApp(makeUnstructuredApp("argocd", "child", specA()), "child", parent, tc.breadcrumb, "argocd", branch, "example/repo")
			assert.NoError(t, err)
			assert.Equal(t, "root", child.ParentName)
			assert.Equal(t, tc.breadcrumb, child.FileName)
			assert.Equal(t, git.Target, child.Branch)
		})
	}

	// Roots built the normal way have no parent.
	root := argoapplication.NewArgoResource(makeUnstructuredApp("argocd", "root", specA()), argoapplication.Application, "root", "root", "clusters/root.yaml", git.Target)
	assert.Empty(t, root.ParentName)
}
