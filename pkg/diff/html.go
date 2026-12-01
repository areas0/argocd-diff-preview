package diff

import (
	"fmt"
	"html"
	"strings"

	"github.com/dag-andersen/argocd-diff-preview/pkg/matching"
)

type HTMLOutput struct {
	title           string
	summary         string
	sections        []HTMLSection
	statsInfo       StatsInfo
	selectionInfo   SelectionInfo
	deletionWarning string // HTML banner rendered when the diff includes deletions
	warningsSection string // HTML list of per-app render failures (soft errors)
}

// htmlTemplate mirrors markdownTemplate's structure:
// title, summary, optional banners, outer <details>Details</details> wrapper
// containing all per-app sections, optional selection changes, then stats.
const htmlTemplate = `
<html>
<head>
<meta charset="utf-8">
<style>
body {
	font-family: arial;
}
.container {
	margin: auto;
	width: 910px;
}
.diffs {
	margin: 20px 0 20px 0;
}
.diff_container {
	width: 910px;
	overflow-x: scroll;
	border-radius: 8px;
	background:rgb(239, 239, 239);
	scrollbar-width: none;
	margin: 10px 0 10px 0;
}
table {
	font-family: monospace;
	border-spacing: 0px;
	width: 100%;
}
tr.normal_line {
	background:rgb(239, 239, 239);
}
tr.added_line {
	background:rgb(169, 216, 184);
}
tr.removed_line {
	background:rgb(247, 149, 173);
}
tr.comment_line {
	background:rgb(197, 194, 194);
}
.resource_header {
	font-family: monospace;
	font-size: 14px;
	color: rgb(80, 80, 80);
	margin: 15px 0 5px 0;
	padding: 0;
}
.resource_header:first-of-type {
	margin-top: 10px;
}
pre {
	margin: 0;
	padding-left: 15px;
	padding-right: 15px;
}
table.kind-summary {
	width: auto;
	margin: 10px 0;
	border-collapse: collapse;
}
table.kind-summary th, table.kind-summary td {
	padding: 4px 10px;
	border: 1px solid rgb(200, 200, 200);
	vertical-align: top;
}
blockquote {
	border-left: 4px solid rgb(220, 120, 120);
	margin: 10px 0;
	padding: 8px 12px;
	background: rgb(250, 240, 240);
}
.app_header {
	margin-top: 20px;
}
</style>
</head>
<body>
<div class="container">
<h1>%title%</h1>

<p>Summary:</p>
<pre>%summary%</pre>
%deletion_warning%
%warnings_section%
<details>
<summary>Details</summary>
<div class="diffs">
%app_diffs%
</div>
</details>
%selection_changes%
<pre>%info_box%</pre>
</div>
</body>
</html>
`

type HTMLSection struct {
	appName     string
	filePath    string
	appURL      string
	appAction   matching.DiffAction
	resources   []ResourceSection
	emptyReason matching.EmptyReason
}

// emptyReasonHTML returns the HTML-formatted message for an EmptyReason
func emptyReasonHTML(reason matching.EmptyReason) string {
	switch reason {
	case matching.EmptyReasonNoResources:
		return "<p><em>Application rendered no resources</em></p>"
	case matching.EmptyReasonHiddenDiff:
		return "<p><em>Diff hidden because <code>--hide-deleted-app-diff</code> is enabled</em></p>"
	default:
		return "<p><em>Empty for unknown reason</em></p>"
	}
}

const htmlLine = `
	<tr class="%s"><td><pre>%s</pre></td></tr>`

// renderHTMLDiffTable renders the +/-/context line table for a single
// resource diff, identical to the previous behaviour.
func renderHTMLDiffTable(content string) string {
	var body strings.Builder
	body.WriteString(`<div class="diff_container">` + "\n<table>\n")
	for line := range strings.Lines(content) {
		line = strings.TrimRight(line, " \t\r\n")
		if len(line) == 0 {
			continue
		}
		switch line[0] {
		case '@':
			fmt.Fprintf(&body, htmlLine, "comment_line", html.EscapeString(line))
		case '-':
			fmt.Fprintf(&body, htmlLine, "removed_line", html.EscapeString(line))
		case '+':
			fmt.Fprintf(&body, htmlLine, "added_line", html.EscapeString(line))
		default:
			fmt.Fprintf(&body, htmlLine, "normal_line", html.EscapeString(line))
		}
	}
	body.WriteString("\n</table>\n</div>\n")
	return body.String()
}

// renderHTMLResourceBlock renders a single resource's heading + diff table
// under an inner per-action group. Skipped resources emit a small italic
// placeholder instead of the table.
func renderHTMLResourceBlock(action resourceAction, r ResourceSection) string {
	header := resourceMDHeader(r) // same format in both outputs: "Kind namespace/name (apiVersion)"
	var out strings.Builder
	fmt.Fprintf(&out, `<h4 class="resource_header">%s</h4>`+"\n", html.EscapeString(header))
	if r.IsSkipped {
		out.WriteString("<p><em>Skipped</em></p>\n")
		return out.String()
	}
	// Prepend the @@ pseudo-header into the diff content so the rendered
	// table carries the same cue as the markdown output.
	verb := resourceActionVerb(action)
	content := fmt.Sprintf("@@ Resource %s: %s @@\n%s", verb, header, strings.TrimRight(r.Content, "\n"))
	out.WriteString(renderHTMLDiffTable(content))
	return out.String()
}

// printHTMLSection renders one app's section. Structure mirrors the markdown
// layout: H3 heading, optional per-Kind summary table, then one
// `<details><summary>Action</summary>` block per action with resource
// diffs inside.
func (h *HTMLSection) printHTMLSection() string {
	var b strings.Builder

	suffix := fmt.Sprintf("(%s)", h.filePath)
	if h.appURL != "" {
		suffix = fmt.Sprintf(`(%s) [<a href="%s">link</a>]`, html.EscapeString(h.filePath), html.EscapeString(h.appURL))
	} else {
		suffix = fmt.Sprintf("(%s)", html.EscapeString(h.filePath))
	}
	fmt.Fprintf(&b, `<h3 class="app_header">%s %s</h3>`+"\n", html.EscapeString(h.appName), suffix)
	fmt.Fprintf(&b, `<pre>@@ Application %s: %s (%s) @@</pre>`+"\n",
		appActionVerb(h.appAction), html.EscapeString(h.appName), html.EscapeString(h.filePath))

	if len(h.resources) == 0 {
		b.WriteString(emptyReasonHTML(h.emptyReason))
		b.WriteString("\n")
		return b.String()
	}

	if tbl := buildKindSummaryTableHTML(h.appAction, h.resources); tbl != "" {
		b.WriteString("<p>Resources changed (by type):</p>\n")
		b.WriteString(tbl)
	}

	for _, group := range groupResourcesByAction(h.appAction, h.resources) {
		fmt.Fprintf(&b, "<details>\n<summary>%s</summary>\n", resourceActionLabel(group.action))
		for _, r := range group.resources {
			b.WriteString(renderHTMLResourceBlock(group.action, r))
		}
		b.WriteString("</details>\n")
	}

	return b.String()
}

func (h *HTMLOutput) printDiff() string {
	var sectionsDiff strings.Builder

	for _, section := range h.sections {
		sectionsDiff.WriteString(section.printHTMLSection())
	}

	if sectionsDiff.Len() == 0 {
		sectionsDiff.WriteString("No changes found")
	}

	output := strings.ReplaceAll(htmlTemplate, "%title%", h.title)
	output = strings.ReplaceAll(output, "%summary%", strings.TrimSpace(h.summary))
	// Optional banners surface above the outer <details>Details</details>
	// wrapper; collapse to empty when the upstream builders returned empty so
	// the rendered HTML stays clean for diffs without deletions / soft errors.
	output = strings.ReplaceAll(output, "%deletion_warning%", h.deletionWarning)
	output = strings.ReplaceAll(output, "%warnings_section%", h.warningsSection)
	output = strings.ReplaceAll(output, "%app_diffs%", strings.TrimSpace(sectionsDiff.String()))
	selection_changes := ""
	if s := h.selectionInfo.String(); s != "" {
		selection_changes = fmt.Sprintf("\n<pre>%s</pre>\n<br>\n", s)
	}
	output = strings.ReplaceAll(output, "%selection_changes%", selection_changes)
	output = strings.ReplaceAll(output, "%info_box%", h.statsInfo.String())
	return strings.TrimSpace(output) + "\n"
}
