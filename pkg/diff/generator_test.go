package diff

import (
	"strings"
	"testing"

	"github.com/dag-andersen/argocd-diff-preview/pkg/extract"
	"github.com/dag-andersen/argocd-diff-preview/pkg/matching"
)

// Tests for buildMatchingSummary

func TestBuildMatchingSummary_NoDiffs(t *testing.T) {
	result := buildSummary(nil)
	if result != "No changes found" {
		t.Errorf("expected 'No changes found', got %q", result)
	}
}

func TestBuildMatchingSummary_EmptySlice(t *testing.T) {
	result := buildSummary([]matching.AppDiff{})
	if result != "No changes found" {
		t.Errorf("expected 'No changes found', got %q", result)
	}
}

func TestBuildMatchingSummary_OnlyAdded(t *testing.T) {
	// The feat-iterative-pattern layout omits per-app (+N|-M) ChangeStats
	// from the ± lines — reviewers read those counts from the individual
	// diffs instead. The Total line must still be present.
	diffs := []matching.AppDiff{
		{NewName: "app-1", Action: matching.ActionAdded, AddedLines: 10},
		{NewName: "app-2", Action: matching.ActionAdded, AddedLines: 5},
	}

	result := buildSummary(diffs)

	if !strings.Contains(result, "Total: 2 apps changed") {
		t.Errorf("expected total-apps line, got:\n%s", result)
	}
	if !strings.Contains(result, "Added (2):") {
		t.Errorf("expected 'Added (2):', got:\n%s", result)
	}
	if !strings.Contains(result, "+ app-1\n") {
		t.Errorf("expected '+ app-1' without ChangeStats, got:\n%s", result)
	}
	if !strings.Contains(result, "+ app-2\n") {
		t.Errorf("expected '+ app-2' without ChangeStats, got:\n%s", result)
	}
	// ChangeStats must not leak into the summary.
	if strings.Contains(result, "(+10)") || strings.Contains(result, "(+5)") {
		t.Errorf("summary must not include per-app ChangeStats, got:\n%s", result)
	}
	// Only the section for the action that is present should render.
	if strings.Contains(result, "Deleted (") || strings.Contains(result, "Modified (") {
		t.Errorf("should not emit empty Deleted/Modified sections, got:\n%s", result)
	}
}

func TestBuildMatchingSummary_OnlyDeleted(t *testing.T) {
	diffs := []matching.AppDiff{
		{OldName: "app-1", Action: matching.ActionDeleted, DeletedLines: 15},
	}

	result := buildSummary(diffs)

	if !strings.Contains(result, "Deleted (1):") {
		t.Errorf("expected 'Deleted (1):', got:\n%s", result)
	}
	if !strings.Contains(result, "- app-1\n") {
		t.Errorf("expected '- app-1' without ChangeStats, got:\n%s", result)
	}
	if strings.Contains(result, "(-15)") {
		t.Errorf("summary must not include per-app ChangeStats, got:\n%s", result)
	}
}

func TestBuildMatchingSummary_OnlyModified(t *testing.T) {
	diffs := []matching.AppDiff{
		{OldName: "app-1", NewName: "app-1", Action: matching.ActionModified, AddedLines: 3, DeletedLines: 2},
	}

	result := buildSummary(diffs)

	if !strings.Contains(result, "Modified (1):") {
		t.Errorf("expected 'Modified (1):', got:\n%s", result)
	}
	if !strings.Contains(result, "± app-1\n") {
		t.Errorf("expected '± app-1' without ChangeStats, got:\n%s", result)
	}
	if strings.Contains(result, "(+3|-2)") {
		t.Errorf("summary must not include per-app ChangeStats, got:\n%s", result)
	}
}

func TestBuildMatchingSummary_MixedActions(t *testing.T) {
	diffs := []matching.AppDiff{
		{OldName: "deleted-app", Action: matching.ActionDeleted, DeletedLines: 20},
		{OldName: "mod-app", NewName: "mod-app", Action: matching.ActionModified, AddedLines: 5, DeletedLines: 3},
		{NewName: "new-app", Action: matching.ActionAdded, AddedLines: 12},
	}

	result := buildSummary(diffs)

	if !strings.Contains(result, "Added (1):") {
		t.Errorf("expected 'Added (1):', got:\n%s", result)
	}
	if !strings.Contains(result, "Deleted (1):") {
		t.Errorf("expected 'Deleted (1):', got:\n%s", result)
	}
	if !strings.Contains(result, "Modified (1):") {
		t.Errorf("expected 'Modified (1):', got:\n%s", result)
	}
}

func TestBuildMatchingSummary_RenamedApp(t *testing.T) {
	diffs := []matching.AppDiff{
		{OldName: "old-name", NewName: "new-name", Action: matching.ActionModified, AddedLines: 1},
	}

	result := buildSummary(diffs)

	// PrettyName for renamed app should show "old-name -> new-name"
	if !strings.Contains(result, "± old-name -> new-name") {
		t.Errorf("expected renamed app in summary, got:\n%s", result)
	}
}

func TestBuildMatchingSummary_NoChangeStats(t *testing.T) {
	// An app with 0 added and 0 deleted lines should show no stats
	diffs := []matching.AppDiff{
		{OldName: "app-1", NewName: "app-1", Action: matching.ActionModified},
	}

	result := buildSummary(diffs)

	// ChangeStats() returns "" when both are 0, so just the name
	if !strings.Contains(result, "± app-1\n") {
		t.Errorf("expected 'app-1' without stats, got:\n%s", result)
	}
}

// Tests for buildAppURLFromDiff

func TestBuildAppURLFromDiff(t *testing.T) {
	tests := []struct {
		name     string
		diff     matching.AppDiff
		baseURL  string
		expected string
	}{
		{
			name:     "empty base URL",
			diff:     matching.AppDiff{OldName: "my-app", NewName: "my-app"},
			baseURL:  "",
			expected: "",
		},
		{
			name:     "prefers old name",
			diff:     matching.AppDiff{OldName: "old-app", NewName: "new-app"},
			baseURL:  "https://argocd.example.com",
			expected: "https://argocd.example.com/applications/old-app",
		},
		{
			name:     "falls back to new name when no old name",
			diff:     matching.AppDiff{NewName: "new-app"},
			baseURL:  "https://argocd.example.com",
			expected: "https://argocd.example.com/applications/new-app",
		},
		{
			name:     "both names empty",
			diff:     matching.AppDiff{},
			baseURL:  "https://argocd.example.com",
			expected: "",
		},
		{
			name:     "trailing slash in base URL",
			diff:     matching.AppDiff{OldName: "my-app"},
			baseURL:  "https://argocd.example.com/",
			expected: "https://argocd.example.com/applications/my-app",
		},
		{
			name:     "multiple trailing slashes in base URL",
			diff:     matching.AppDiff{OldName: "my-app"},
			baseURL:  "https://argocd.example.com///",
			expected: "https://argocd.example.com/applications/my-app",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := buildAppURLFromDiff(tc.diff, tc.baseURL)
			if result != tc.expected {
				t.Errorf("buildAppURLFromDiff() = %q, want %q", result, tc.expected)
			}
		})
	}
}

// Tests for buildMatchingSections

func TestBuildMatchingSections_Empty(t *testing.T) {
	md, html := buildMatchingSections(nil, "")
	if len(md) != 0 {
		t.Errorf("expected 0 markdown sections, got %d", len(md))
	}
	if len(html) != 0 {
		t.Errorf("expected 0 html sections, got %d", len(html))
	}
}

func TestBuildMatchingSections_WithResources(t *testing.T) {
	diffs := []matching.AppDiff{
		{
			OldName:       "my-app",
			NewName:       "my-app",
			OldSourcePath: "/path/to/app",
			NewSourcePath: "/path/to/app",
			Action:        matching.ActionModified,
			Resources: []matching.ResourceDiff{
				{
					Kind:      "Deployment",
					Name:      "my-deploy",
					Namespace: "default",
					Content:   "-replicas: 1\n+replicas: 3\n",
				},
			},
		},
	}

	md, html := buildMatchingSections(diffs, "https://argocd.example.com")

	if len(md) != 1 {
		t.Fatalf("expected 1 markdown section, got %d", len(md))
	}
	if len(html) != 1 {
		t.Fatalf("expected 1 html section, got %d", len(html))
	}

	// Check markdown section
	if md[0].appName != "my-app" {
		t.Errorf("expected appName='my-app', got %q", md[0].appName)
	}
	if md[0].filePath != "/path/to/app" {
		t.Errorf("expected filePath='/path/to/app', got %q", md[0].filePath)
	}
	if md[0].appURL != "https://argocd.example.com/applications/my-app" {
		t.Errorf("expected appURL with my-app, got %q", md[0].appURL)
	}
	if len(md[0].resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(md[0].resources))
	}
	if md[0].resources[0].Header != "Deployment: default/my-deploy" {
		t.Errorf("expected resource header, got %q", md[0].resources[0].Header)
	}

	// HTML section should mirror markdown
	if html[0].appName != md[0].appName {
		t.Errorf("html and markdown appName should match")
	}
	if html[0].appURL != md[0].appURL {
		t.Errorf("html and markdown appURL should match")
	}
}

func TestBuildMatchingSections_SkippedResource(t *testing.T) {
	diffs := []matching.AppDiff{
		{
			NewName:       "my-app",
			NewSourcePath: "/path",
			Action:        matching.ActionModified,
			Resources: []matching.ResourceDiff{
				{
					Kind:      "Secret",
					Name:      "my-secret",
					Namespace: "default",
					IsSkipped: true,
				},
			},
		},
	}

	md, _ := buildMatchingSections(diffs, "")
	if len(md) != 1 || len(md[0].resources) != 1 {
		t.Fatalf("expected 1 section with 1 resource")
	}
	if !md[0].resources[0].IsSkipped {
		t.Error("expected resource to be marked as skipped")
	}
}

func TestBuildMatchingSections_NoURL(t *testing.T) {
	diffs := []matching.AppDiff{
		{
			NewName:       "my-app",
			NewSourcePath: "/path",
			Action:        matching.ActionAdded,
		},
	}

	md, _ := buildMatchingSections(diffs, "")
	if md[0].appURL != "" {
		t.Errorf("expected empty appURL when no argocdUIURL, got %q", md[0].appURL)
	}
}

// ── classifyResourceChange ────────────────────────────────────────────────────

func TestClassifyResourceChange_SkippedAlwaysUnchanged(t *testing.T) {
	r := matching.ResourceDiff{IsSkipped: true, AddedLines: 5, DeletedLines: 3}
	if got := classifyResourceChange(matching.ActionModified, r); got != resourceUnchanged {
		t.Errorf("skipped resource must be resourceUnchanged, got %v", got)
	}
}

func TestClassifyResourceChange_ZeroLinesUnchanged(t *testing.T) {
	// Guard rail: a resource with no line counts is not a real change even
	// when its enclosing app is Added (the zero value for DiffAction).
	// Without this rule, test fixtures that synthesize resources without
	// line counts would spuriously inflate the per-Kind table.
	r := matching.ResourceDiff{AddedLines: 0, DeletedLines: 0}
	if got := classifyResourceChange(matching.ActionAdded, r); got != resourceUnchanged {
		t.Errorf("zero-line resource in Added app must be resourceUnchanged, got %v", got)
	}
}

func TestClassifyResourceChange_AppActionDominates(t *testing.T) {
	r := matching.ResourceDiff{AddedLines: 3, DeletedLines: 0}
	if got := classifyResourceChange(matching.ActionDeleted, r); got != resourceDeleted {
		t.Errorf("deleted app overrides line-count inference, got %v", got)
	}
}

func TestClassifyResourceChange_LineCountInference(t *testing.T) {
	cases := []struct {
		name string
		r    matching.ResourceDiff
		want resourceAction
	}{
		{"pure add", matching.ResourceDiff{AddedLines: 3}, resourceAdded},
		{"pure delete", matching.ResourceDiff{DeletedLines: 4}, resourceDeleted},
		{"mixed", matching.ResourceDiff{AddedLines: 2, DeletedLines: 1}, resourceModified},
	}
	for _, tc := range cases {
		if got := classifyResourceChange(matching.ActionModified, tc.r); got != tc.want {
			t.Errorf("%s: want %v got %v", tc.name, tc.want, got)
		}
	}
}

// ── buildDeletionWarning ──────────────────────────────────────────────────────

func TestBuildDeletionWarning_NoDeletions(t *testing.T) {
	diffs := []matching.AppDiff{
		{NewName: "added", Action: matching.ActionAdded, Resources: []matching.ResourceDiff{{Kind: "Service", AddedLines: 3}}},
		{OldName: "modified", NewName: "modified", Action: matching.ActionModified, Resources: []matching.ResourceDiff{{Kind: "Deployment", AddedLines: 1, DeletedLines: 0}}},
	}
	md, h := buildDeletionWarning(diffs)
	if md != "" || h != "" {
		t.Errorf("expected empty warning when nothing is deleted, got md=%q html=%q", md, h)
	}
}

func TestBuildDeletionWarning_AppDeleted(t *testing.T) {
	diffs := []matching.AppDiff{
		{OldName: "gone", Action: matching.ActionDeleted},
	}
	md, h := buildDeletionWarning(diffs)
	if !strings.Contains(md, "⚠️") || !strings.Contains(md, "deletions") {
		t.Errorf("markdown banner missing, got %q", md)
	}
	if !strings.Contains(h, "⚠️") || !strings.Contains(h, "deletions") {
		t.Errorf("html banner missing, got %q", h)
	}
}

func TestBuildDeletionWarning_ResourceDeletedInsideModifiedApp(t *testing.T) {
	// A single resource deletion inside an otherwise-kept app must trigger
	// the banner — partial deletions are the most common dangerous case.
	diffs := []matching.AppDiff{
		{
			OldName: "app", NewName: "app",
			Action: matching.ActionModified,
			Resources: []matching.ResourceDiff{
				{Kind: "Deployment", DeletedLines: 4},
			},
		},
	}
	md, _ := buildDeletionWarning(diffs)
	if md == "" {
		t.Error("expected deletion banner when a resource inside a modified app is deleted")
	}
}

// ── buildWarningsSection ──────────────────────────────────────────────────────

func TestBuildWarningsSection_Empty(t *testing.T) {
	md, h := buildWarningsSection(nil)
	if md != "" || h != "" {
		t.Errorf("expected empty output for no warnings, got md=%q html=%q", md, h)
	}
}

func TestBuildWarningsSection_OneWarning(t *testing.T) {
	warnings := []extract.Warning{
		{AppName: "flaky", SourcePath: "apps/flaky.yaml", Branch: "target", Message: "repo fetch failed"},
	}
	md, h := buildWarningsSection(warnings)
	if !strings.Contains(md, "1 application(s) failed") {
		t.Errorf("markdown summary missing, got %q", md)
	}
	if !strings.Contains(md, "flaky") || !strings.Contains(md, "apps/flaky.yaml") || !strings.Contains(md, "target") || !strings.Contains(md, "repo fetch failed") {
		t.Errorf("markdown body missing details, got %q", md)
	}
	if !strings.Contains(h, "flaky") || !strings.Contains(h, "apps/flaky.yaml") {
		t.Errorf("html body missing details, got %q", h)
	}
}

func TestBuildWarningsSection_UnknownSourcePath(t *testing.T) {
	warnings := []extract.Warning{
		{AppName: "x", Branch: "base", Message: "timeout"},
	}
	md, _ := buildWarningsSection(warnings)
	if !strings.Contains(md, "(unknown)") {
		t.Errorf("empty source path must render as (unknown), got %q", md)
	}
}

// ── aggregateByKind / buildKindSummaryTable ───────────────────────────────────

func TestAggregateByKind_GroupsAndSkipsUnchanged(t *testing.T) {
	rows := aggregateByKind(matching.ActionModified, []ResourceSection{
		{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "added-dep", AddedLines: 3, DeletedLines: 0},
		{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "mixed-dep", AddedLines: 2, DeletedLines: 2},
		{Kind: "Service", APIVersion: "v1", Namespace: "ns", Name: "gone", AddedLines: 0, DeletedLines: 4},
		{Kind: "ConfigMap", IsSkipped: true},
		{Kind: "Namespace"}, // zero lines → not classified
	})
	if len(rows) != 2 {
		t.Fatalf("expected 2 kind rows (Deployment, Service), got %d: %+v", len(rows), rows)
	}
	// sorted alphabetically; Deployment should have 1 added + 1 modified, Service 1 deleted.
	if rows[0].kind != "Deployment" || len(rows[0].added) != 1 || len(rows[0].modified) != 1 || len(rows[0].deleted) != 0 {
		t.Errorf("unexpected Deployment row: %+v", rows[0])
	}
	// Resource labels must carry apiVersion so reviewers can disambiguate.
	if rows[0].added[0] != "ns/added-dep (apps/v1)" {
		t.Errorf("Deployment added label missing apiVersion: %q", rows[0].added[0])
	}
	if rows[1].kind != "Service" || len(rows[1].deleted) != 1 || rows[1].deleted[0] != "ns/gone (v1)" {
		t.Errorf("unexpected Service row: %+v", rows[1])
	}
}

func TestBuildKindSummaryTable_Empty(t *testing.T) {
	tbl := buildKindSummaryTable(matching.ActionModified, []ResourceSection{
		{Kind: "Deployment", IsSkipped: true},
	})
	if tbl != "" {
		t.Errorf("expected empty table when only skipped resources, got %q", tbl)
	}
}

func TestBuildKindSummaryTable_RendersHeader(t *testing.T) {
	tbl := buildKindSummaryTable(matching.ActionModified, []ResourceSection{
		{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "web", AddedLines: 3},
	})
	if !strings.Contains(tbl, "| Kind | Added | Modified | Deleted |") {
		t.Errorf("expected header row, got %q", tbl)
	}
	// Badge sits in the Kind column; the resource id goes in the Added column.
	if !strings.Contains(tbl, "| Deployment — 🟢1 - 🟡0 - 🔴0 | ns/web (apps/v1) | - | - |") {
		t.Errorf("expected Deployment row with badge + id, got %q", tbl)
	}
}

func TestBuildKindSummaryTable_MultipleIDsJoined(t *testing.T) {
	// Multiple resources of the same Kind in the same action bucket must
	// share a single cell joined by <br>.
	tbl := buildKindSummaryTable(matching.ActionModified, []ResourceSection{
		{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "a", AddedLines: 1, DeletedLines: 1},
		{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "b", AddedLines: 2, DeletedLines: 2},
	})
	if !strings.Contains(tbl, "ns/a (apps/v1)<br>ns/b (apps/v1)") {
		t.Errorf("expected <br>-joined ids in Modified column, got %q", tbl)
	}
}

func TestBuildKindSummaryTable_ClusterScopedResource(t *testing.T) {
	// Resources with no namespace (e.g. CRDs) must render without a leading slash.
	tbl := buildKindSummaryTable(matching.ActionAdded, []ResourceSection{
		{Kind: "ClusterRole", APIVersion: "rbac.authorization.k8s.io/v1", Name: "reader", AddedLines: 5},
	})
	if !strings.Contains(tbl, "reader (rbac.authorization.k8s.io/v1)") {
		t.Errorf("cluster-scoped resource label should omit namespace, got %q", tbl)
	}
}

// ── buildSummary with resource recap ──────────────────────────────────────────

func TestBuildSummary_ResourceRecapPresent(t *testing.T) {
	diffs := []matching.AppDiff{
		{
			NewName: "added-app",
			Action:  matching.ActionAdded,
			Resources: []matching.ResourceDiff{
				{Kind: "Deployment", AddedLines: 10},
				{Kind: "Service", AddedLines: 5},
			},
			AddedLines: 15,
		},
	}
	summary := buildSummary(diffs)
	if !strings.Contains(summary, "Resource recap:") {
		t.Errorf("expected Resource recap block in summary, got:\n%s", summary)
	}
	// Added / Deleted / Modified order — single space after the label.
	if !strings.Contains(summary, "Added: 2\n") {
		t.Errorf("expected 'Added: 2' in recap, got:\n%s", summary)
	}
	// Deleted must appear before Modified in the new layout.
	iDeleted := strings.Index(summary, "Deleted:")
	iModified := strings.Index(summary, "Modified:")
	if iDeleted < 0 || iModified < 0 || iDeleted > iModified {
		t.Errorf("Deleted must precede Modified in recap: del=%d mod=%d\n%s", iDeleted, iModified, summary)
	}
}

func TestBuildSummary_NoRecapWhenNoResources(t *testing.T) {
	diffs := []matching.AppDiff{
		{NewName: "added-app", Action: matching.ActionAdded, AddedLines: 3},
	}
	summary := buildSummary(diffs)
	if strings.Contains(summary, "Resource recap:") {
		t.Errorf("recap must be omitted when no resources have changes, got:\n%s", summary)
	}
}
