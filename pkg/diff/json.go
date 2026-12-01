package diff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dag-andersen/argocd-diff-preview/pkg/extract"
	"github.com/dag-andersen/argocd-diff-preview/pkg/matching"
	"github.com/dag-andersen/argocd-diff-preview/pkg/utils"
)

// JSONSchemaVersion identifies the diff.json contract. Consumers should
// check it before reading the rest of the document. The matching JSON
// Schema lives in docs/diff.schema.json.
const JSONSchemaVersion = "argocd-diff-preview/v1"

// JSONReport is the root of diff.json, written when --json-output is set.
//
// It is a structured view of exactly what the matcher produced for one run
// (one cluster). It adds no interpretation: counts come from the same helpers
// as the markdown summary, and resource diffs are the raw unified diff text.
// Unlike diff.md, nothing is ever truncated (--max-diff-length does not apply).
type JSONReport struct {
	Schema      string        `json:"schema"`
	Title       string        `json:"title"`
	GeneratedAt string        `json:"generatedAt"`
	Totals      JSONTotals    `json:"totals"`
	Stats       JSONStats     `json:"stats"`
	Warnings    []JSONWarning `json:"warnings"`
	Apps        []JSONApp     `json:"apps"`
}

// JSONTotals holds run-wide app and resource counts. They equal the
// numbers in the diff.md summary ("Total: N apps changed" and "Resource recap").
type JSONTotals struct {
	Apps      JSONCounts `json:"apps"`
	Resources JSONCounts `json:"resources"`
}

// JSONCounts is an added/modified/deleted tally.
type JSONCounts struct {
	Added    int `json:"added"`
	Modified int `json:"modified"`
	Deleted  int `json:"deleted"`
}

// JSONStats carries the run statistics also shown in the markdown footer.
type JSONStats struct {
	ApplicationCount    int `json:"applicationCount"`
	FullDurationSeconds int `json:"fullDurationSeconds"`
}

// JSONWarning is a non-fatal per-app render failure
// (--render-errors-as-warnings).
type JSONWarning struct {
	AppID   string `json:"appId"`
	AppName string `json:"appName"`
	Message string `json:"message"`
}

// JSONApp is one changed application, in matcher order (deleted, modified,
// added; then by name and path).
type JSONApp struct {
	// ID is "<name>@<sourcePath>" built from PrettyName/PrettyPath, so it is
	// stable across runs and unique within one run.
	ID      string `json:"id"`
	Name    string `json:"name"`
	OldName string `json:"oldName,omitempty"`
	// Parent is the name of the parent Application for app-of-apps children.
	// It may name an app that is absent from Apps (unchanged parent).
	Parent string `json:"parent,omitempty"`
	// SourcePath is only set for root apps; children carry the parent link
	// in Parent instead of the "parent: <name>" breadcrumb.
	SourcePath  string          `json:"sourcePath,omitempty"`
	Status      string          `json:"status"`
	EmptyReason string          `json:"emptyReason"`
	Kinds       []JSONKindCount `json:"kinds"`
	Lines       JSONLines       `json:"lines"`
	Resources   []JSONResource  `json:"resources"`
}

// JSONKindCount is one row of the per-Kind table shown in diff.md.
type JSONKindCount struct {
	Kind     string `json:"kind"`
	Added    int    `json:"added"`
	Modified int    `json:"modified"`
	Deleted  int    `json:"deleted"`
}

// JSONLines counts added and deleted diff lines.
type JSONLines struct {
	Add int `json:"add"`
	Del int `json:"del"`
}

// JSONResource is one changed resource. Resources that classifyResourceChange
// reports as unchanged (skipped by an ignore rule, or zero-line) are not
// listed, so they never count in totals or kinds either.
type JSONResource struct {
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	Namespace  string `json:"namespace"`
	Name       string `json:"name"`
	// Old* are only set when the matcher paired a renamed resource.
	OldKind       string    `json:"oldKind,omitempty"`
	OldName       string    `json:"oldName,omitempty"`
	OldNamespace  string    `json:"oldNamespace,omitempty"`
	OldAPIVersion string    `json:"oldApiVersion,omitempty"`
	Status        string    `json:"status"`
	Lines         JSONLines `json:"lines"`
	Skipped       bool      `json:"skipped"`
	// Diff is the unified diff text, the same as the diff.md fence body
	// without the "@@ Resource ... @@" pseudo-header line.
	Diff string `json:"diff"`
}

// emptyReasonString maps matching.EmptyReason to its contract value.
func emptyReasonString(r matching.EmptyReason) string {
	switch r {
	case matching.EmptyReasonNoResources:
		return "no-resources"
	case matching.EmptyReasonHiddenDiff:
		return "hidden-diff"
	default:
		return "none"
	}
}

// firstNonEmpty returns a if set, else b.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// buildJSONReport turns the matcher output into a JSONReport. The clock is
// injected so tests can produce deterministic golden files.
func buildJSONReport(
	title string,
	diffs []matching.AppDiff,
	statsInfo StatsInfo,
	warnings []extract.Warning,
	now time.Time,
) JSONReport {
	appCounts := countAppActions(diffs)
	resCounts := countResourceActions(diffs)

	report := JSONReport{
		Schema:      JSONSchemaVersion,
		Title:       title,
		GeneratedAt: now.UTC().Format(time.RFC3339),
		Totals: JSONTotals{
			Apps:      JSONCounts{Added: appCounts.added, Modified: appCounts.modified, Deleted: appCounts.deleted},
			Resources: JSONCounts{Added: resCounts.added, Modified: resCounts.modified, Deleted: resCounts.deleted},
		},
		Stats: JSONStats{
			ApplicationCount:    statsInfo.ApplicationCount,
			FullDurationSeconds: int(statsInfo.FullDuration.Round(time.Second) / time.Second),
		},
		Warnings: make([]JSONWarning, 0, len(warnings)),
		Apps:     make([]JSONApp, 0, len(diffs)),
	}

	for _, w := range warnings {
		report.Warnings = append(report.Warnings, JSONWarning{
			AppID:   w.AppId,
			AppName: w.AppName,
			Message: w.Message,
		})
	}

	for _, d := range diffs {
		report.Apps = append(report.Apps, buildJSONApp(d))
	}

	return report
}

// buildJSONApp converts one matching.AppDiff into a JSONApp.
func buildJSONApp(d matching.AppDiff) JSONApp {
	app := JSONApp{
		ID:          fmt.Sprintf("%s@%s", d.PrettyName(), d.PrettyPath()),
		Name:        firstNonEmpty(d.NewName, d.OldName),
		Parent:      d.ParentName,
		Status:      d.Action.String(),
		EmptyReason: emptyReasonString(d.EmptyReason),
		Kinds:       []JSONKindCount{},
		Lines:       JSONLines{Add: d.AddedLines, Del: d.DeletedLines},
		Resources:   []JSONResource{},
	}
	if d.OldName != "" && d.NewName != "" && d.OldName != d.NewName {
		app.OldName = d.OldName
	}
	if d.ParentName == "" {
		app.SourcePath = firstNonEmpty(d.NewSourcePath, d.OldSourcePath)
	}

	// Per-Kind counts reuse the markdown table aggregation (sorted by Kind).
	for _, row := range aggregateByKind(d.Action, toResourceSections(d)) {
		app.Kinds = append(app.Kinds, JSONKindCount{
			Kind:     row.kind,
			Added:    len(row.added),
			Modified: len(row.modified),
			Deleted:  len(row.deleted),
		})
	}

	// Resources keep the matcher order.
	for _, r := range d.Resources {
		action := classifyResourceChange(d.Action, r)
		if action == resourceUnchanged {
			continue
		}
		app.Resources = append(app.Resources, JSONResource{
			Kind:          r.Kind,
			APIVersion:    r.APIVersion,
			Namespace:     r.Namespace,
			Name:          r.Name,
			OldKind:       r.OldKind,
			OldName:       r.OldName,
			OldNamespace:  r.OldNamespace,
			OldAPIVersion: r.OldAPIVersion,
			Status:        resourceActionVerb(action),
			Lines:         JSONLines{Add: r.AddedLines, Del: r.DeletedLines},
			Skipped:       r.IsSkipped,
			Diff:          strings.TrimRight(r.Content, "\n"),
		})
	}

	return app
}

// marshalJSONReport encodes the report with 2-space indentation and a
// trailing newline. HTML escaping is disabled so diff text containing <, >
// or & stays readable.
func marshalJSONReport(report JSONReport) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		return nil, fmt.Errorf("failed to encode diff.json: %w", err)
	}
	return buf.Bytes(), nil
}

// writeJSONReport writes the report to path.
func writeJSONReport(path string, report JSONReport) error {
	data, err := marshalJSONReport(report)
	if err != nil {
		return err
	}
	return utils.WriteFile(path, string(data))
}
