package diff

import (
	"strings"
	"testing"
	"time"

	"github.com/dag-andersen/argocd-diff-preview/pkg/matching"
)

// These tests cover the HTML output under the feat-iterative-pattern layout:
//   - <h3> per-app header with optional [link](url)
//   - <pre>@@ Application <verb>: ... @@</pre> pseudo-header
//   - per-Kind summary table (badges in Kind column, resource IDs in action columns)
//   - inner <details><summary>Action</summary> groups with resource blocks
//   - outer <details><summary>Details</summary> wrapping all app sections
//
// Like the markdown tests, they focus on structural contracts and substring
// checks rather than exact byte-for-byte snapshots.

func TestHTMLSection_PrintHTMLSection_Basic(t *testing.T) {
	section := HTMLSection{
		appName:   "my-app",
		filePath:  "path/to/app",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{
				Kind: "Deployment", APIVersion: "apps/v1", Namespace: "default", Name: "my-deploy",
				AddedLines: 1, DeletedLines: 1,
				Content: "+replicas: 3\n-replicas: 1\n",
			},
		},
	}

	result := section.printHTMLSection()

	if !strings.Contains(result, `<h3 class="app_header">my-app (path/to/app)</h3>`) {
		t.Errorf("expected H3 app header, got:\n%s", result)
	}
	if !strings.Contains(result, "@@ Application modified: my-app (path/to/app) @@") {
		t.Errorf("expected @@ Application @@ pseudo-header, got:\n%s", result)
	}
	if !strings.Contains(result, `<h4 class="resource_header">Deployment default/my-deploy (apps/v1)</h4>`) {
		t.Errorf("expected resource header with Kind + ns/name + apiVersion, got:\n%s", result)
	}
	if !strings.Contains(result, "added_line") {
		t.Errorf("expected added_line class for + line, got:\n%s", result)
	}
	if !strings.Contains(result, "removed_line") {
		t.Errorf("expected removed_line class for - line, got:\n%s", result)
	}
}

func TestHTMLSection_PrintHTMLSection_WithURL(t *testing.T) {
	section := HTMLSection{
		appName:   "my-app",
		filePath:  "path/to/app",
		appURL:    "https://argocd.example.com/applications/my-app",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "t",
				AddedLines: 0, DeletedLines: 0, Content: " unchanged\n"},
		},
	}
	result := section.printHTMLSection()
	if !strings.Contains(result, `<a href="https://argocd.example.com/applications/my-app">link</a>`) {
		t.Errorf("expected link in H3 suffix when appURL is set, got:\n%s", result)
	}
}

func TestHTMLSection_PrintHTMLSection_EmptyResources(t *testing.T) {
	section := HTMLSection{
		appName:     "my-app",
		filePath:    "path/to/app",
		appAction:   matching.ActionAdded,
		resources:   []ResourceSection{},
		emptyReason: matching.EmptyReasonNoResources,
	}
	result := section.printHTMLSection()
	if !strings.Contains(result, "Application rendered no resources") {
		t.Errorf("expected empty-reason message, got:\n%s", result)
	}
	if strings.Contains(result, "<summary>Modified</summary>") {
		t.Errorf("empty app should not emit inner action groups, got:\n%s", result)
	}
}

func TestHTMLSection_PrintHTMLSection_SkippedResource(t *testing.T) {
	section := HTMLSection{
		appName:   "my-app",
		filePath:  "path/to/app",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "Secret", APIVersion: "v1", Namespace: "default", Name: "creds", IsSkipped: true},
		},
	}
	result := section.printHTMLSection()
	if !strings.Contains(result, "Skipped") {
		t.Errorf("expected Skipped placeholder, got:\n%s", result)
	}
	if strings.Contains(result, "diff_container") {
		t.Errorf("skipped resource must not render diff table, got:\n%s", result)
	}
}

func TestHTMLSection_PrintHTMLSection_GroupsByAction(t *testing.T) {
	// Mixed actions → one <details><summary>Action</summary> per non-empty bucket
	// in Added → Modified → Deleted order.
	section := HTMLSection{
		appName:   "mixed",
		filePath:  "mixed.yaml",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "ConfigMap", APIVersion: "v1", Namespace: "ns", Name: "new", AddedLines: 3, Content: "+x\n"},
			{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "mod", AddedLines: 1, DeletedLines: 1, Content: "-old\n+new\n"},
			{Kind: "Service", APIVersion: "v1", Namespace: "ns", Name: "gone", DeletedLines: 4, Content: "-a\n-b\n-c\n-d\n"},
		},
	}
	result := section.printHTMLSection()
	iAdded := strings.Index(result, "<summary>Added</summary>")
	iMod := strings.Index(result, "<summary>Modified</summary>")
	iDel := strings.Index(result, "<summary>Deleted</summary>")
	if iAdded < 0 || iMod < 0 || iDel < 0 {
		t.Fatalf("missing action summary: Added=%d Modified=%d Deleted=%d", iAdded, iMod, iDel)
	}
	if !(iAdded < iMod && iMod < iDel) {
		t.Errorf("action groups out of order: Added=%d Modified=%d Deleted=%d", iAdded, iMod, iDel)
	}
}

func TestHTMLSection_PrintHTMLSection_CommentLine(t *testing.T) {
	section := HTMLSection{
		appName:   "my-app",
		filePath:  "path/to/app",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "t",
				AddedLines: 0, DeletedLines: 0, Content: "@@ skipped 5 lines (10 -> 15) @@\n"},
		},
	}
	// Resources with zero line counts are classified as unchanged by
	// classifyResourceChange and so end up in no action bucket. We need a
	// resource that actually renders — give it fake line counts.
	section.resources[0].AddedLines = 1
	result := section.printHTMLSection()
	if !strings.Contains(result, "comment_line") {
		t.Errorf("expected comment_line class for @@ hunk header, got:\n%s", result)
	}
}

func TestHTMLSection_PrintHTMLSection_NormalLine(t *testing.T) {
	section := HTMLSection{
		appName:   "my-app",
		filePath:  "path/to/app",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "t",
				AddedLines: 1, Content: "+ apiVersion: apps/v1\n context\n"},
		},
	}
	result := section.printHTMLSection()
	if !strings.Contains(result, "normal_line") {
		t.Errorf("expected normal_line class for context line, got:\n%s", result)
	}
}

func TestHTMLSection_PrintHTMLSection_HTMLEscaping(t *testing.T) {
	// Metadata that could break the HTML output (angle brackets, ampersands,
	// script tags) must be escaped everywhere it surfaces.
	section := HTMLSection{
		appName:   "my-app<script>alert(1)</script>",
		filePath:  "path/to/<app>",
		appURL:    "https://example.com/app?a=1&b=2",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "ConfigMap", APIVersion: "v1", Namespace: "default", Name: "<test>",
				AddedLines: 1, Content: "+key: <value>&data\n"},
		},
	}
	result := section.printHTMLSection()
	if strings.Contains(result, "<script>alert(1)</script>") {
		t.Errorf("app name must be HTML-escaped, got raw <script> tag:\n%s", result)
	}
	if !strings.Contains(result, "&lt;app&gt;") {
		t.Errorf("file path must be HTML-escaped, got:\n%s", result)
	}
	if !strings.Contains(result, "&lt;value&gt;") {
		t.Errorf("diff content must be HTML-escaped, got:\n%s", result)
	}
}

// Tests for HTMLOutput.printDiff

func TestHTMLOutput_PrintDiff_Basic(t *testing.T) {
	output := HTMLOutput{
		title:   "Test Diff",
		summary: "Added (1):\n+ my-app",
		sections: []HTMLSection{
			{
				appName:   "my-app",
				filePath:  "path/to/app",
				appAction: matching.ActionAdded,
				resources: []ResourceSection{
					{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "app",
						AddedLines: 1, Content: "+replicas: 3\n"},
				},
			},
		},
		statsInfo: StatsInfo{
			ApplicationCount: 1,
			FullDuration:     time.Second * 10,
		},
	}
	result := output.printDiff()
	if !strings.Contains(result, "<h1>Test Diff</h1>") {
		t.Errorf("expected H1 title, got:\n%s", result)
	}
	if !strings.Contains(result, "Applications: 1") {
		t.Errorf("expected stats, got:\n%s", result)
	}
	// Outer <details>Details</details> wraps the app diffs. Look for the H3
	// app header specifically — plain "my-app" also appears in the Summary
	// block above the Details wrapper.
	iOuter := strings.Index(result, "<summary>Details</summary>")
	iApp := strings.Index(result, `<h3 class="app_header">my-app`)
	if iOuter < 0 || iApp < 0 || !(iOuter < iApp) {
		t.Errorf("app section must sit inside the outer Details wrapper: outer=%d app=%d\n%s", iOuter, iApp, result)
	}
}

func TestHTMLOutput_PrintDiff_BannersAboveDetails(t *testing.T) {
	out := HTMLOutput{
		title:           "t",
		summary:         "s",
		deletionWarning: `<blockquote>⚠️ deletions</blockquote>`,
		warningsSection: `<details><summary>⚠️ 1 failed</summary></details>`,
		sections: []HTMLSection{
			{appName: "a", filePath: "p", appAction: matching.ActionModified},
		},
	}
	rendered := out.printDiff()
	iDel := strings.Index(rendered, "⚠️ deletions")
	iWarn := strings.Index(rendered, "⚠️ 1 failed")
	iDetails := strings.Index(rendered, "<summary>Details</summary>")
	if iDel < 0 || iWarn < 0 || iDetails < 0 {
		t.Fatalf("missing banner or Details wrapper: del=%d warn=%d details=%d", iDel, iWarn, iDetails)
	}
	if !(iDel < iDetails && iWarn < iDetails) {
		t.Errorf("banners must sit above the Details wrapper: del=%d warn=%d details=%d", iDel, iWarn, iDetails)
	}
}

func TestHTMLOutput_PrintDiff_OptionalBannersCollapse(t *testing.T) {
	out := HTMLOutput{
		title:   "t",
		summary: "s",
		sections: []HTMLSection{
			{appName: "a", filePath: "p", appAction: matching.ActionModified},
		},
	}
	rendered := out.printDiff()
	if strings.Contains(rendered, "%deletion_warning%") || strings.Contains(rendered, "%warnings_section%") {
		t.Errorf("optional-banner placeholders leaked into HTML output: %q", rendered)
	}
}
