package diff

import (
	"strings"
	"testing"

	"github.com/dag-andersen/argocd-diff-preview/pkg/matching"
)

// These tests cover the feat-iterative-pattern-style markdown layout:
//   - `### AppName (path)` H3 + fenced `@@ Application <verb>: ... @@`
//   - per-Kind summary table with badges in the Kind column and resource IDs
//     in the action columns
//   - `<details><summary>Action</summary>` groups with `#### Kind ns/name (apiVersion)`
//     headings and `@@ Resource <verb>: ... @@` pseudo-headers inside the diff fence
//   - outer `<details><summary>Details</summary>` wrapper at the top level
//   - `Total: N apps changed` + `Resource recap` (Added/Deleted/Modified order)
//
// They focus on structural contracts, not exact byte-for-byte snapshots, so
// minor tweaks to whitespace or blank-line handling do not require test edits.

func TestMarkdownSection_Build_FullLayout(t *testing.T) {
	section := MarkdownSection{
		appName:   "my-app",
		filePath:  "path/to/app.yaml",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{
				Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "web",
				AddedLines: 2, DeletedLines: 1,
				Content: " unchanged\n-old\n+new\n",
			},
		},
	}
	content, truncated := section.build(5000)
	if truncated {
		t.Fatalf("expected no truncation at 5000 bytes, got truncated=true")
	}

	// App heading must be H3 with path in parens, no <details><summary> wrapper.
	if !strings.Contains(content, "### my-app (path/to/app.yaml)") {
		t.Errorf("missing H3 app header: %q", content)
	}
	// App-level pseudo-header inside a diff fence.
	if !strings.Contains(content, "```diff\n@@ Application modified: my-app (path/to/app.yaml) @@\n```") {
		t.Errorf("missing @@ Application modified @@ pseudo-header in diff fence: %q", content)
	}
	// Kind table with badges + resource id + apiVersion.
	if !strings.Contains(content, "| Deployment — 🟢0 - 🟡1 - 🔴0 | - | ns/web (apps/v1) | - |") {
		t.Errorf("missing or wrong kind table row: %q", content)
	}
	// Inner <details><summary>Modified</summary> wraps the resource.
	if !strings.Contains(content, "<details>\n<summary>Modified</summary>") {
		t.Errorf("missing inner Modified details block: %q", content)
	}
	// Resource heading without colon, with apiVersion.
	if !strings.Contains(content, "#### Deployment ns/web (apps/v1)") {
		t.Errorf("missing new-style resource heading: %q", content)
	}
	// Resource-level pseudo-header.
	if !strings.Contains(content, "@@ Resource modified: Deployment ns/web (apps/v1) @@") {
		t.Errorf("missing @@ Resource modified @@ pseudo-header: %q", content)
	}
}

func TestMarkdownSection_Build_AppHeaderWithLink(t *testing.T) {
	section := MarkdownSection{
		appName:   "my-app",
		filePath:  "path.yaml",
		appURL:    "https://argocd.example.com/applications/my-app",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "Service", APIVersion: "v1", Namespace: "ns", Name: "svc", AddedLines: 1, Content: "+x\n"},
		},
	}
	content, _ := section.build(5000)
	if !strings.Contains(content, "### my-app (path.yaml) [link](https://argocd.example.com/applications/my-app)") {
		t.Errorf("H3 header must carry the [link](url) suffix when --argocd-ui-url is set: %q", content)
	}
}

func TestMarkdownSection_Build_GroupsByAction(t *testing.T) {
	// A Modified app with a mix of added, modified, and deleted resources
	// must produce one <details><summary>Action</summary> per non-empty
	// bucket, in Added → Modified → Deleted order.
	section := MarkdownSection{
		appName:   "mixed",
		filePath:  "mixed.yaml",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "ConfigMap", APIVersion: "v1", Namespace: "ns", Name: "added", AddedLines: 3, Content: "+a\n"},
			{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "mod", AddedLines: 1, DeletedLines: 1, Content: "-old\n+new\n"},
			{Kind: "Service", APIVersion: "v1", Namespace: "ns", Name: "gone", DeletedLines: 4, Content: "-x\n-y\n-z\n-w\n"},
		},
	}
	content, _ := section.build(10000)

	// Order matters — "Added" must appear before "Modified" must appear before "Deleted".
	iAdded := strings.Index(content, "<summary>Added</summary>")
	iMod := strings.Index(content, "<summary>Modified</summary>")
	iDel := strings.Index(content, "<summary>Deleted</summary>")
	if iAdded < 0 || iMod < 0 || iDel < 0 {
		t.Fatalf("missing one of the action summaries: Added=%d Modified=%d Deleted=%d", iAdded, iMod, iDel)
	}
	if !(iAdded < iMod && iMod < iDel) {
		t.Errorf("action groups out of order: Added@%d Modified@%d Deleted@%d", iAdded, iMod, iDel)
	}
	// Verbs in the Resource pseudo-headers reflect the group's action.
	if !strings.Contains(content, "@@ Resource added: ConfigMap ns/added (v1) @@") {
		t.Errorf("added resource pseudo-header wrong: %q", content)
	}
	if !strings.Contains(content, "@@ Resource deleted: Service ns/gone (v1) @@") {
		t.Errorf("deleted resource pseudo-header wrong: %q", content)
	}
}

func TestMarkdownSection_Build_NoResources(t *testing.T) {
	// Empty app (e.g. rendered no manifests) still emits the H3 header + app
	// pseudo-header, then an italic placeholder.
	section := MarkdownSection{
		appName:     "empty",
		filePath:    "empty.yaml",
		appAction:   matching.ActionAdded,
		emptyReason: matching.EmptyReasonNoResources,
	}
	content, _ := section.build(2000)
	if !strings.Contains(content, "### empty (empty.yaml)") {
		t.Errorf("missing H3 header for empty app: %q", content)
	}
	if !strings.Contains(content, "_Application rendered no resources_") {
		t.Errorf("expected empty-reason placeholder, got %q", content)
	}
	// Should not render a per-Kind table or inner details when there are no
	// resources at all.
	if strings.Contains(content, "<summary>Modified</summary>") {
		t.Errorf("empty app should not emit inner action groups: %q", content)
	}
}

func TestMarkdownSection_Build_TruncationAppendsWarning(t *testing.T) {
	// Force a tight budget relative to the rendered size — the truncated
	// branch must append the "🚨 Diff is too long" sentinel.
	bigContent := strings.Repeat("+line\n", 200) // ~1200 bytes
	section := MarkdownSection{
		appName:   "big",
		filePath:  "big.yaml",
		appAction: matching.ActionModified,
		resources: []ResourceSection{
			{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "w", AddedLines: 200, Content: bigContent},
		},
	}
	content, truncated := section.build(400)
	if !truncated {
		t.Fatalf("expected truncation at 400-byte budget, got truncated=false (len=%d)", len(content))
	}
	// Either the content was dropped entirely (empty) or the warning sentinel
	// is present. Both outcomes are acceptable for "too small to include".
	if content != "" && !strings.Contains(content, "🚨 Diff is too long") {
		t.Errorf("truncated non-empty output must carry the warning sentinel, got %q", content)
	}
}

func TestMarkdownOutput_PrintDiff_OuterDetailsWrapper(t *testing.T) {
	out := MarkdownOutput{
		title:   "Argo CD Diff Preview",
		summary: "Total: 1 apps changed\n\nModified (1):\n± my-app\n",
		sections: []MarkdownSection{
			{
				appName:   "my-app",
				filePath:  "path.yaml",
				appAction: matching.ActionModified,
				resources: []ResourceSection{
					{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "ns", Name: "w", AddedLines: 1, Content: "+x\n"},
				},
			},
		},
	}
	rendered := out.printDiff(100000)
	// H2 title
	if !strings.Contains(rendered, "## Argo CD Diff Preview") {
		t.Errorf("missing H2 title: %q", rendered)
	}
	// Summary YAML fence.
	if !strings.Contains(rendered, "```yaml\nTotal: 1 apps changed") {
		t.Errorf("summary not wrapped in yaml fence: %q", rendered)
	}
	// Outer <details><summary>Details</summary> wraps app diffs.
	iOuter := strings.Index(rendered, "<details>\n<summary>Details</summary>")
	iApp := strings.Index(rendered, "### my-app")
	iClose := strings.LastIndex(rendered, "</details>")
	if iOuter < 0 || iApp < 0 || iClose < 0 {
		t.Fatalf("missing outer Details wrapper or app header: outer=%d app=%d close=%d", iOuter, iApp, iClose)
	}
	if !(iOuter < iApp && iApp < iClose) {
		t.Errorf("app section must sit inside the outer Details wrapper: outer=%d app=%d close=%d", iOuter, iApp, iClose)
	}
}

func TestMarkdownOutput_PrintDiff_OptionalBannersCollapse(t *testing.T) {
	// When deletionWarning and warningsSection are empty, their placeholders
	// must collapse cleanly without leaving `%deletion_warning%` or
	// `%warnings_section%` literals in the output.
	out := MarkdownOutput{
		title:   "t",
		summary: "s",
		sections: []MarkdownSection{
			{appName: "a", filePath: "p", appAction: matching.ActionModified},
		},
	}
	rendered := out.printDiff(50000)
	if strings.Contains(rendered, "%deletion_warning%") || strings.Contains(rendered, "%warnings_section%") {
		t.Errorf("optional-banner placeholders leaked into output: %q", rendered)
	}
}

func TestMarkdownOutput_PrintDiff_BannersAboveDetails(t *testing.T) {
	// Deletion warning and soft-error warnings block sit above the outer
	// <details>Details</details> so reviewers see them without expanding.
	out := MarkdownOutput{
		title:           "t",
		summary:         "Total: 1 apps changed\n",
		deletionWarning: "> ⚠️ This diff includes deletions\n",
		warningsSection: "> ⚠️ 1 application(s) failed to render\n",
		sections: []MarkdownSection{
			{appName: "a", filePath: "p", appAction: matching.ActionModified},
		},
	}
	rendered := out.printDiff(50000)
	iDel := strings.Index(rendered, "This diff includes deletions")
	iWarn := strings.Index(rendered, "failed to render")
	iDetails := strings.Index(rendered, "<summary>Details</summary>")
	if iDel < 0 || iWarn < 0 || iDetails < 0 {
		t.Fatalf("missing banner or Details wrapper: del=%d warn=%d details=%d", iDel, iWarn, iDetails)
	}
	if !(iDel < iDetails && iWarn < iDetails) {
		t.Errorf("banners must sit above the Details wrapper: del=%d warn=%d details=%d", iDel, iWarn, iDetails)
	}
}
