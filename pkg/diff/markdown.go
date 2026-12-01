package diff

import (
	"fmt"
	"strings"

	"github.com/dag-andersen/argocd-diff-preview/pkg/matching"
	"github.com/rs/zerolog/log"
)

type MarkdownSection struct {
	appName     string
	filePath    string
	appURL      string
	appAction   matching.DiffAction
	resources   []ResourceSection
	emptyReason matching.EmptyReason
}

// emptyReasonMarkdown returns the markdown-formatted message for an EmptyReason
func emptyReasonMarkdown(reason matching.EmptyReason) string {
	switch reason {
	case matching.EmptyReasonNoResources:
		return "_Application rendered no resources_"
	case matching.EmptyReasonHiddenDiff:
		return "_Diff hidden because `--hide-deleted-app-diff` is enabled_"
	default:
		return "_Empty for unknown reason_"
	}
}

var (
	minSizeForSectionContent = 100
	diffTooLongWarning       = "\n🚨 Diff is too long"
)

// appActionVerb returns the verb used in app-level pseudo-headers
// (`@@ Application <verb>: ... @@`).
func appActionVerb(a matching.DiffAction) string {
	switch a {
	case matching.ActionAdded:
		return "added"
	case matching.ActionDeleted:
		return "deleted"
	default:
		// Modified / Unchanged both render as "modified" — unchanged apps are
		// filtered out upstream so in practice this only covers ActionModified.
		return "modified"
	}
}

// resourceActionVerb maps a resourceAction to the verb used in resource-level
// pseudo-headers (`@@ Resource <verb>: ... @@`).
func resourceActionVerb(a resourceAction) string {
	switch a {
	case resourceAdded:
		return "added"
	case resourceDeleted:
		return "deleted"
	default:
		return "modified"
	}
}

// resourceActionLabel maps a resourceAction to the label used in the
// `<summary>` of the inner per-action `<details>` block (title case).
func resourceActionLabel(a resourceAction) string {
	switch a {
	case resourceAdded:
		return "Added"
	case resourceDeleted:
		return "Deleted"
	default:
		return "Modified"
	}
}

// resourceMDHeader builds the per-resource heading used inside each action
// group: `Kind namespace/name (apiVersion)`. Matches the feat-iterative-pattern
// layout exactly — no colon, apiVersion appended in parentheses.
func resourceMDHeader(r ResourceSection) string {
	return fmt.Sprintf("%s %s", r.Kind, resourceLabel(r.Namespace, r.Name, r.APIVersion))
}

// renderResourceBlock returns the markdown for a single resource: a `#### …`
// heading followed by a fenced `diff` block whose first line is a
// `@@ Resource <verb>: ... @@` pseudo-header. Skipped resources emit a short
// italic placeholder instead.
func renderResourceBlock(action resourceAction, r ResourceSection) string {
	header := resourceMDHeader(r)
	if r.IsSkipped {
		return fmt.Sprintf("#### %s\n\n_Skipped_\n\n", header)
	}
	verb := resourceActionVerb(action)
	content := strings.TrimRight(r.Content, "\n")
	return fmt.Sprintf("#### %s\n\n```diff\n@@ Resource %s: %s @@\n%s\n```\n\n", header, verb, header, content)
}

// groupedResources bundles resources by their classified action so the
// renderer can emit one `<details><summary>Action</summary>` block per
// action type that actually contains content.
type groupedResources struct {
	action    resourceAction
	resources []ResourceSection
}

// groupResourcesByAction splits a section's resources into per-action groups
// in the order Added, Modified, Deleted. Empty groups are omitted. Skipped
// resources are attached to the "Modified" group so the reviewer still sees
// them listed but rendered as a "_Skipped_" placeholder.
func groupResourcesByAction(appAction matching.DiffAction, resources []ResourceSection) []groupedResources {
	byAction := map[resourceAction][]ResourceSection{}
	for _, r := range resources {
		if r.IsSkipped {
			// Skipped resources have no meaningful classification; keep them
			// in the Modified bucket so users still see them surface under
			// the most common heading.
			byAction[resourceModified] = append(byAction[resourceModified], r)
			continue
		}
		act := classifyResourceChange(appAction, matching.ResourceDiff{
			AddedLines:   r.AddedLines,
			DeletedLines: r.DeletedLines,
		})
		if act == resourceUnchanged {
			continue
		}
		byAction[act] = append(byAction[act], r)
	}
	order := []resourceAction{resourceAdded, resourceModified, resourceDeleted}
	var out []groupedResources
	for _, a := range order {
		if len(byAction[a]) > 0 {
			out = append(out, groupedResources{action: a, resources: byAction[a]})
		}
	}
	return out
}

// markdownAppHeader renders the per-app heading + the fenced
// `@@ Application <verb>: AppName (path) @@` pseudo-header that follows it.
// The `[link](url)` suffix is only emitted when --argocd-ui-url is set.
func markdownAppHeader(m *MarkdownSection) string {
	suffix := fmt.Sprintf("(%s)", m.filePath)
	if m.appURL != "" {
		suffix += fmt.Sprintf(" [link](%s)", m.appURL)
	}
	return fmt.Sprintf("### %s %s\n\n```diff\n@@ Application %s: %s %s @@\n```\n\n",
		m.appName, suffix, appActionVerb(m.appAction), m.appName, suffix)
}

// build returns the section content and a boolean indicating whether it was
// truncated. The layout is:
//
//	### AppName (filePath) [link]
//
//	```diff
//	@@ Application <verb>: AppName (filePath) @@
//	```
//
//	Resources changed (by type):
//	| Kind | Added | Modified | Deleted |
//	|------|-------|----------|---------|
//	| Deployment — 🟢0 - 🟡2 - 🔴0 | - | ns/a (apps/v1)<br>ns/b (apps/v1) | - |
//
//	<details><summary>Modified</summary>
//
//	#### Deployment ns/a (apps/v1)
//
//	```diff
//	@@ Resource modified: Deployment ns/a (apps/v1) @@
//	...
//	```
//
//	</details>
//
// Sections are separated by a trailing blank line so they render cleanly
// when stacked inside the outer `<details>Details</details>` wrapper from
// the markdown template.
func (m *MarkdownSection) build(maxSize int) (string, bool) {
	header := markdownAppHeader(m)
	footer := "\n"

	var body strings.Builder
	if len(m.resources) == 0 {
		body.WriteString(emptyReasonMarkdown(m.emptyReason))
		body.WriteString("\n\n")
	} else {
		if tbl := buildKindSummaryTable(m.appAction, m.resources); tbl != "" {
			body.WriteString("Resources changed (by type):\n\n")
			body.WriteString(tbl)
			body.WriteString("\n")
		}
		for _, group := range groupResourcesByAction(m.appAction, m.resources) {
			fmt.Fprintf(&body, "<details>\n<summary>%s</summary>\n\n", resourceActionLabel(group.action))
			for _, r := range group.resources {
				body.WriteString(renderResourceBlock(group.action, r))
			}
			body.WriteString("</details>\n\n")
		}
	}

	totalSize := len(header) + body.Len() + len(footer)
	if totalSize <= maxSize {
		log.Debug().Msgf("Markdown - Diff section fits in space: %d <= %d", totalSize, maxSize)
		return header + body.String() + footer, false
	}

	log.Debug().Msgf("Markdown - diff section does not fit in space: %d > %d", totalSize, maxSize)

	spaceForBody := maxSize - len(header) - len(footer) - len(diffTooLongWarning) - 1 // -1 for the "\n" after warning

	if spaceForBody < minSizeForSectionContent {
		log.Debug().Msgf("Markdown - available space is below threshold %d, returning empty string", minSizeForSectionContent)
		return "", true
	}

	// Progressive fill: emit the per-Kind table first (always small), then
	// iterate groups and their resources, emitting each group's
	// <details><summary>Action</summary>...</details> wrapper lazily as soon
	// as its first resource is written. Stop as soon as the budget is
	// exhausted; optionally truncate the diff content of the resource that
	// would have overflowed so the reader still sees a preview.
	var truncatedBody strings.Builder
	if tbl := buildKindSummaryTable(m.appAction, m.resources); tbl != "" {
		intro := "Resources changed (by type):\n\n"
		if truncatedBody.Len()+len(intro)+len(tbl)+1 <= spaceForBody {
			truncatedBody.WriteString(intro)
			truncatedBody.WriteString(tbl)
			truncatedBody.WriteString("\n")
		}
	}

	groupOpen := false
	var currentAction resourceAction
	closeGroup := func() {
		if groupOpen {
			truncatedBody.WriteString("</details>\n\n")
			groupOpen = false
		}
	}
	openGroup := func(a resourceAction) {
		if groupOpen && currentAction == a {
			return
		}
		closeGroup()
		fmt.Fprintf(&truncatedBody, "<details>\n<summary>%s</summary>\n\n", resourceActionLabel(a))
		groupOpen = true
		currentAction = a
	}

	for _, group := range groupResourcesByAction(m.appAction, m.resources) {
		for _, r := range group.resources {
			part := renderResourceBlock(group.action, r)
			groupOpenCost := 0
			if !groupOpen || currentAction != group.action {
				groupOpenCost = len(fmt.Sprintf("<details>\n<summary>%s</summary>\n\n", resourceActionLabel(group.action)))
			}
			closeCost := len("</details>\n\n")
			if truncatedBody.Len()+groupOpenCost+len(part)+closeCost <= spaceForBody {
				openGroup(group.action)
				truncatedBody.WriteString(part)
				continue
			}
			if r.IsSkipped {
				closeGroup()
				goto done
			}
			// Partially include the resource's content so reviewers see at
			// least a preview. Structure: heading + fenced diff preamble +
			// truncated content + fence close.
			resHeader := fmt.Sprintf("#### %s\n\n```diff\n@@ Resource %s: %s @@\n",
				resourceMDHeader(r), resourceActionVerb(group.action), resourceMDHeader(r))
			resFooter := "\n```\n\n"
			remaining := spaceForBody - truncatedBody.Len() - groupOpenCost - len(resHeader) - len(resFooter) - closeCost
			if remaining > minSizeForSectionContent {
				content := strings.TrimRight(r.Content, "\n")
				truncated := content[:min(remaining, len(content))]
				truncated = strings.TrimRight(truncated, " \t\n\r")
				openGroup(group.action)
				truncatedBody.WriteString(resHeader)
				truncatedBody.WriteString(truncated)
				truncatedBody.WriteString(resFooter)
			}
			closeGroup()
			goto done
		}
	}
done:
	closeGroup()

	log.Debug().Msgf("Markdown - returning truncated content with warning")
	return header + truncatedBody.String() + diffTooLongWarning + "\n" + footer, true
}

type MarkdownOutput struct {
	title           string
	summary         string
	sections        []MarkdownSection
	statsInfo       StatsInfo
	selectionInfo   SelectionInfo
	deletionWarning string // blockquote banner rendered when the diff includes deletions
	warningsSection string // per-app render failures captured via --render-errors-as-warnings
}

// markdownTemplate renders the full diff document.
//
// Layout (matches the feat-iterative-pattern branch):
//
//	## <title>
//
//	Summary:
//	```yaml
//	<summary>
//	```
//
//	<deletion banner, if any>
//	<warnings section, if any>
//	<details>
//	<summary>Details</summary>
//
//	<per-app sections>
//
//	</details>
//	<selection changes, if any>
//	<stats>
//
// The outer `<details>Details</details>` keeps the entire per-app block
// collapsible — reviewers skim the summary first and only expand when they
// want to drill into the diffs.
const markdownTemplate = `
## %title%

Summary:
` + "```yaml" + `
%summary%
` + "```" + `
%deletion_warning%
%warnings_section%
<details>
<summary>Details</summary>

%app_diffs%

</details>
%selection_changes%
%info_box%
`

func (m *MarkdownOutput) printDiff(maxDiffMessageCharCount uint) string {

	output := strings.ReplaceAll(markdownTemplate, "%title%", m.title)
	output = strings.ReplaceAll(output, "%summary%", strings.TrimSpace(m.summary))
	// Deletion banner and warnings section: render surrounded by blank lines
	// when present, collapse entirely to empty when not, so the template does
	// not leak stray newlines into diffs without these blocks.
	deletionBlock := ""
	if m.deletionWarning != "" {
		deletionBlock = "\n" + strings.TrimRight(m.deletionWarning, "\n") + "\n"
	}
	output = strings.ReplaceAll(output, "%deletion_warning%", deletionBlock)
	warningsBlock := ""
	if m.warningsSection != "" {
		warningsBlock = "\n" + strings.TrimRight(m.warningsSection, "\n") + "\n"
	}
	output = strings.ReplaceAll(output, "%warnings_section%", warningsBlock)
	selection_changes := ""
	if s := m.selectionInfo.String(); s != "" {
		selection_changes = fmt.Sprintf("\n%s\n", s)
	}
	output = strings.ReplaceAll(output, "%selection_changes%", selection_changes)

	// the InfoBox has a dynamic size. This is a problem for the integration tests, because the output is not deterministic.
	// By adding a buffer, we ensure availableSpaceForDetailedDiff has a fixed size
	infoBoxBufferSize := 80

	warningMessage := fmt.Sprintf("⚠️⚠️⚠️ Diff exceeds max length of %d characters. Truncating to fit. This can be adjusted with the `--max-diff-length` flag",
		maxDiffMessageCharCount)

	availableSpaceForDetailedDiff := int(maxDiffMessageCharCount) - len(output) - len(warningMessage) - infoBoxBufferSize

	log.Debug().Msgf("availableSpaceForDetailedDiff: %d", availableSpaceForDetailedDiff)

	var sectionsDiff strings.Builder

	spaceRemaining := availableSpaceForDetailedDiff
	AddWarning := false

	for _, section := range m.sections {
		if spaceRemaining <= 0 {
			break
		}
		sectionContent, truncated := section.build(spaceRemaining)
		sectionsDiff.WriteString(sectionContent)
		if truncated {
			AddWarning = true
		}
		spaceRemaining -= len(sectionContent)
	}

	if AddWarning {
		sectionsDiff.WriteString(warningMessage)
	}

	if sectionsDiff.Len() == 0 {
		sectionsDiff.WriteString("No changes found")
	}

	output = strings.ReplaceAll(output, "%info_box%", m.statsInfo.String())
	output = strings.ReplaceAll(output, "%app_diffs%", strings.TrimSpace(sectionsDiff.String()))

	output = strings.TrimSpace(output) + "\n"

	if AddWarning {
		// log warning
		log.Warn().Msgf("🚨 Markdown diff is too long, which exceeds --max-diff-length (%d). Truncating to %d characters. This can be adjusted with the `--max-diff-length` flag", maxDiffMessageCharCount, len(output))
		log.Warn().Msgf("🚨 HTML diff is not affected by this truncation")
	}

	return output
}
