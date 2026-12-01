package diff

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/dag-andersen/argocd-diff-preview/pkg/extract"
	gitt "github.com/dag-andersen/argocd-diff-preview/pkg/git"
	"github.com/dag-andersen/argocd-diff-preview/pkg/matching"
	"github.com/dag-andersen/argocd-diff-preview/pkg/resource_filter"
	"github.com/dag-andersen/argocd-diff-preview/pkg/utils"
	"github.com/rs/zerolog/log"
)

// htmlEscape is a small alias so the warnings/deletion builders don't each
// need to import "html". It lives in this file because pkg/diff/html.go
// already pulls the same package.
func htmlEscape(s string) string { return html.EscapeString(s) }

// GeneratePreview generates a diff using similarity-based matching instead of ID-based matching.
// This correctly handles cases where apps or resources are renamed.
//
// warnings carries non-fatal per-app render failures collected when
// --render-errors-as-warnings is set. When non-empty they are rendered in a
// dedicated "Warnings" section above the stats block of both markdown and
// HTML outputs.
func GeneratePreview(
	title string,
	outputFolder string,
	baseBranch *gitt.Branch,
	targetBranch *gitt.Branch,
	baseManifests []extract.ExtractedApp,
	targetManifests []extract.ExtractedApp,
	diffIgnoreRegex *string,
	lineCount uint,
	maxCharCount uint,
	hideDeletedAppDiff bool,
	statsInfo StatsInfo,
	selectionInfo SelectionInfo,
	argocdUIURL string,
	ignoreResourceRules []resource_filter.IgnoreResourceRule,
	warnings []extract.Warning,
	jsonOutput bool, // also write diff.json (structured, never truncated)
) (time.Duration, error) {
	startTime := time.Now()
	maxDiffMessageCharCount := maxCharCount
	if maxDiffMessageCharCount <= 0 {
		maxDiffMessageCharCount = 65536
	}

	log.Info().Msgf("🔮 Generating diff between %s and %s",
		baseBranch.Name, targetBranch.Name)

	// Set default context line count if not provided
	if lineCount <= 0 {
		lineCount = 3
	}

	// Generate diffs using the matching package
	appDiffs, err := matching.GenerateAppDiffs(baseManifests, targetManifests, lineCount, diffIgnoreRegex, ignoreResourceRules)
	if err != nil {
		return time.Since(startTime), fmt.Errorf("failed to generate matching diffs: %w", err)
	}

	// Handle hideDeletedAppDiff option
	if hideDeletedAppDiff {
		for i := range appDiffs {
			if appDiffs[i].Action == matching.ActionDeleted {
				appDiffs[i].Resources = nil
				appDiffs[i].AddedLines = 0
				appDiffs[i].DeletedLines = 0
				appDiffs[i].EmptyReason = matching.EmptyReasonHiddenDiff
			}
		}
	}

	// Build summary
	summary := buildSummary(appDiffs)

	// Global deletion warning — flagged up-front so reviewers see it before scrolling
	// through per-app details. Triggered when at least one app action is Deleted,
	// or any resource inside a kept app is purely deleted.
	deletionWarningMD, deletionWarningHTML := buildDeletionWarning(appDiffs)

	// Warnings section (soft errors) — a blockquote listing every failed app.
	warningsMD, warningsHTML := buildWarningsSection(warnings)

	// Convert to markdown/HTML sections
	markdownSections, htmlSections := buildMatchingSections(appDiffs, argocdUIURL)

	// Markdown
	log.Debug().Msg("Creating markdown output")
	markdownOutput := MarkdownOutput{
		title:            title,
		summary:          summary,
		sections:         markdownSections,
		statsInfo:        statsInfo,
		selectionInfo:    selectionInfo,
		deletionWarning:  deletionWarningMD,
		warningsSection:  warningsMD,
	}
	markdown := markdownOutput.printDiff(maxDiffMessageCharCount)
	markdownPath := fmt.Sprintf("%s/diff.md", outputFolder)
	log.Debug().Msgf("Writing markdown output to %s", markdownPath)
	if err := utils.WriteFile(markdownPath, markdown); err != nil {
		return time.Since(startTime), fmt.Errorf("failed to write markdown: %w", err)
	}
	log.Debug().Msgf("Wrote markdown output to %s", markdownPath)

	// HTML
	log.Debug().Msg("Creating html output")
	htmlOutput := HTMLOutput{
		title:            title,
		summary:          summary,
		sections:         htmlSections,
		statsInfo:        statsInfo,
		selectionInfo:    selectionInfo,
		deletionWarning:  deletionWarningHTML,
		warningsSection:  warningsHTML,
	}
	htmlDiff := htmlOutput.printDiff()
	htmlPath := fmt.Sprintf("%s/diff.html", outputFolder)
	log.Debug().Msgf("Writing html output to %s", htmlPath)
	if err := utils.WriteFile(htmlPath, htmlDiff); err != nil {
		return time.Since(startTime), fmt.Errorf("failed to write html: %w", err)
	}
	log.Debug().Msgf("Wrote html output to %s", htmlPath)

	// JSON (opt-in via --json-output). Built from the same appDiffs as the
	// markdown/HTML, after the hide-deleted-app-diff adjustment above.
	if jsonOutput {
		jsonPath := fmt.Sprintf("%s/diff.json", outputFolder)
		report := buildJSONReport(title, appDiffs, statsInfo, warnings, time.Now())
		if err := writeJSONReport(jsonPath, report); err != nil {
			return time.Since(startTime), fmt.Errorf("failed to write json: %w", err)
		}
		log.Debug().Msgf("Wrote json output to %s", jsonPath)
	}

	log.Info().Msgf("🙏 Please check the %s and %s files for differences", markdownPath, htmlPath)

	return time.Since(startTime), nil
}

// buildSummary builds a summary string from AppDiffs.
//
// Layout matches the feat-iterative-pattern branch: a `Total: N apps changed`
// line, then the Added/Deleted/Modified app lists (no per-app change stats),
// then a `Resource recap` block with per-resource counts in the same
// Added/Deleted/Modified order. Reviewers read the recap to understand
// resource-level blast radius beyond just the app count.
func buildSummary(diffs []matching.AppDiff) string {
	if len(diffs) == 0 {
		return "No changes found"
	}

	var summaryBuilder strings.Builder

	appCounts := countAppActions(diffs)
	addedCount, deletedCount, modifiedCount := appCounts.added, appCounts.deleted, appCounts.modified

	totalApps := addedCount + deletedCount + modifiedCount
	fmt.Fprintf(&summaryBuilder, "Total: %d apps changed\n", totalApps)

	if addedCount > 0 {
		fmt.Fprintln(&summaryBuilder)
		fmt.Fprintf(&summaryBuilder, "Added (%d):\n", addedCount)
		for _, d := range diffs {
			if d.Action == matching.ActionAdded {
				fmt.Fprintf(&summaryBuilder, "+ %s\n", d.PrettyName())
			}
		}
	}

	if deletedCount > 0 {
		fmt.Fprintln(&summaryBuilder)
		fmt.Fprintf(&summaryBuilder, "Deleted (%d):\n", deletedCount)
		for _, d := range diffs {
			if d.Action == matching.ActionDeleted {
				fmt.Fprintf(&summaryBuilder, "- %s\n", d.PrettyName())
			}
		}
	}

	if modifiedCount > 0 {
		fmt.Fprintln(&summaryBuilder)
		fmt.Fprintf(&summaryBuilder, "Modified (%d):\n", modifiedCount)
		for _, d := range diffs {
			if d.Action == matching.ActionModified {
				fmt.Fprintf(&summaryBuilder, "± %s\n", d.PrettyName())
			}
		}
	}

	// Resource-level recap in Added / Deleted / Modified order.
	resCounts := countResourceActions(diffs)
	resAdded, resDeleted, resModified := resCounts.added, resCounts.deleted, resCounts.modified
	if resAdded+resModified+resDeleted > 0 {
		fmt.Fprintln(&summaryBuilder)
		fmt.Fprintln(&summaryBuilder, "Resource recap:")
		fmt.Fprintf(&summaryBuilder, "  Added: %d\n", resAdded)
		fmt.Fprintf(&summaryBuilder, "  Deleted: %d\n", resDeleted)
		fmt.Fprintf(&summaryBuilder, "  Modified: %d\n", resModified)
	}

	return summaryBuilder.String()
}

// actionCounts holds added/modified/deleted tallies. Shared by the markdown
// summary and the JSON totals so both outputs always report the same numbers.
type actionCounts struct {
	added    int
	modified int
	deleted  int
}

// countAppActions tallies apps by their matcher action (unchanged apps are
// already filtered out by the matcher).
func countAppActions(diffs []matching.AppDiff) actionCounts {
	var c actionCounts
	for _, d := range diffs {
		switch d.Action {
		case matching.ActionAdded:
			c.added++
		case matching.ActionDeleted:
			c.deleted++
		case matching.ActionModified:
			c.modified++
		}
	}
	return c
}

// countResourceActions tallies every resource of every app with
// classifyResourceChange. Resources classified as unchanged (skipped or
// zero-line) are not counted.
func countResourceActions(diffs []matching.AppDiff) actionCounts {
	var c actionCounts
	for _, d := range diffs {
		for _, r := range d.Resources {
			switch classifyResourceChange(d.Action, r) {
			case resourceAdded:
				c.added++
			case resourceDeleted:
				c.deleted++
			case resourceModified:
				c.modified++
			}
		}
	}
	return c
}

// resourceAction categorises a single ResourceDiff as added/modified/deleted
// so both the summary recap and the per-Kind table can share one rule.
type resourceAction int

const (
	resourceUnchanged resourceAction = iota
	resourceAdded
	resourceModified
	resourceDeleted
)

// classifyResourceChange derives a ResourceDiff's action. For added or deleted
// apps the action is fixed; for modified apps we infer from line counts.
//
// A resource with zero line counts and no skip flag is treated as unchanged
// even when its enclosing app is Added/Deleted. The matching engine always
// reports non-zero line counts for real resources; zero counts either come
// from a test fixture or from a resource that was stripped (e.g. emptied by
// ignoreDifferences). Either way there is nothing useful to surface in the
// per-Kind table or resource recap.
func classifyResourceChange(appAction matching.DiffAction, r matching.ResourceDiff) resourceAction {
	if r.IsSkipped {
		return resourceUnchanged
	}
	if r.AddedLines == 0 && r.DeletedLines == 0 {
		return resourceUnchanged
	}
	switch appAction {
	case matching.ActionAdded:
		return resourceAdded
	case matching.ActionDeleted:
		return resourceDeleted
	}
	switch {
	case r.AddedLines > 0 && r.DeletedLines == 0:
		return resourceAdded
	case r.DeletedLines > 0 && r.AddedLines == 0:
		return resourceDeleted
	default:
		return resourceModified
	}
}

// buildDeletionWarning returns a markdown + HTML banner to render above the
// per-app sections when the diff includes any deleted app OR any purely-
// deleted resource inside a surviving app. Returns empty strings when no
// deletions are present so callers can simply insert the result.
func buildDeletionWarning(diffs []matching.AppDiff) (string, string) {
	hasDeletion := false
	for _, d := range diffs {
		if d.Action == matching.ActionDeleted {
			hasDeletion = true
			break
		}
		for _, r := range d.Resources {
			if classifyResourceChange(d.Action, r) == resourceDeleted {
				hasDeletion = true
				break
			}
		}
		if hasDeletion {
			break
		}
	}
	if !hasDeletion {
		return "", ""
	}
	md := "> ⚠️ This diff includes deletions (applications or resources). Review carefully.\n"
	htmlBanner := `<blockquote><strong>⚠️ This diff includes deletions (applications or resources). Review carefully.</strong></blockquote>`
	return md, htmlBanner
}

// buildWarningsSection renders a collapsible list of per-app render failures
// (collected when --render-errors-as-warnings is set) in both markdown and
// HTML. Returns empty strings when no warnings are present.
func buildWarningsSection(warnings []extract.Warning) (string, string) {
	if len(warnings) == 0 {
		return "", ""
	}
	var md strings.Builder
	fmt.Fprintf(&md, "> ⚠️ %d application(s) failed to render and were skipped:\n", len(warnings))
	for _, w := range warnings {
		path := w.SourcePath
		if path == "" {
			path = "(unknown)"
		}
		fmt.Fprintf(&md, "> - `%s` / `%s` (`%s`): %s\n", w.Branch, w.AppName, path, w.Message)
	}

	var h strings.Builder
	fmt.Fprintf(&h, `<details open><summary><strong>⚠️ %d application(s) failed to render and were skipped</strong></summary>`+"\n<ul>\n", len(warnings))
	for _, w := range warnings {
		path := w.SourcePath
		if path == "" {
			path = "(unknown)"
		}
		fmt.Fprintf(&h, "  <li><code>%s</code> / <code>%s</code> (<code>%s</code>): %s</li>\n",
			htmlEscape(string(w.Branch)), htmlEscape(w.AppName), htmlEscape(path), htmlEscape(w.Message))
	}
	h.WriteString("</ul>\n</details>\n")

	return md.String(), h.String()
}

// kindSummaryRow aggregates one row of the per-Kind summary table.
//
// The feat-iterative-pattern layout puts badges (🟢added 🟡modified 🔴deleted
// counts) in the Kind column and the resource identifiers themselves in the
// three action columns — so each row needs both per-action counts and the
// corresponding list of "namespace/name (apiVersion)" entries.
type kindSummaryRow struct {
	kind     string
	added    []string // formatted as "namespace/name (apiVersion)"
	modified []string
	deleted  []string
}

func (r *kindSummaryRow) total() int { return len(r.added) + len(r.modified) + len(r.deleted) }

// resourceLabel renders a resource identifier in the form
// "namespace/name (apiVersion)". Namespace is omitted for cluster-scoped
// resources. The apiVersion is included verbatim (e.g. "apps/v1" or
// "argoproj.io/v1alpha1") so reviewers can disambiguate versioned resources.
func resourceLabel(namespace, name, apiVersion string) string {
	id := name
	if namespace != "" {
		id = namespace + "/" + name
	}
	if apiVersion != "" {
		return id + " (" + apiVersion + ")"
	}
	return id
}

// aggregateByKind rolls up a section's resources into one row per Kind.
// Rows are returned sorted by kind for stable output.
func aggregateByKind(appAction matching.DiffAction, resources []ResourceSection) []kindSummaryRow {
	byKind := make(map[string]*kindSummaryRow)
	for _, r := range resources {
		if r.IsSkipped {
			continue
		}
		kind := r.Kind
		if kind == "" {
			kind = "Unknown"
		}
		row, ok := byKind[kind]
		if !ok {
			row = &kindSummaryRow{kind: kind}
			byKind[kind] = row
		}
		action := classifyResourceChange(appAction, matching.ResourceDiff{
			AddedLines:   r.AddedLines,
			DeletedLines: r.DeletedLines,
		})
		label := resourceLabel(r.Namespace, r.Name, r.APIVersion)
		switch action {
		case resourceAdded:
			row.added = append(row.added, label)
		case resourceModified:
			row.modified = append(row.modified, label)
		case resourceDeleted:
			row.deleted = append(row.deleted, label)
		}
	}
	rows := make([]kindSummaryRow, 0, len(byKind))
	for _, row := range byKind {
		if row.total() == 0 {
			continue
		}
		rows = append(rows, *row)
	}
	// Stable alphabetical order by Kind so snapshot tests are deterministic.
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0 && rows[j-1].kind > rows[j].kind; j-- {
			rows[j-1], rows[j] = rows[j], rows[j-1]
		}
	}
	return rows
}

// joinLabelsMD joins resource labels with a <br> separator for rendering
// inside a markdown table cell. Markdown parsers treat literal <br> tags as
// line breaks inside tables, which is how the feat-iterative-pattern layout
// shows multiple resources in a single cell.
func joinLabelsMD(labels []string) string {
	if len(labels) == 0 {
		return "-"
	}
	return strings.Join(labels, "<br>")
}

// kindBadge renders the "🟢N - 🟡N - 🔴N" badge that decorates the Kind
// column in the per-app summary table.
func kindBadge(row kindSummaryRow) string {
	return fmt.Sprintf("🟢%d - 🟡%d - 🔴%d", len(row.added), len(row.modified), len(row.deleted))
}

// buildKindSummaryTable renders a per-Kind summary table for a single app in
// markdown. Each row is:
//
//	| Kind — 🟢N - 🟡N - 🔴N | <added IDs or -> | <modified IDs or -> | <deleted IDs or -> |
//
// Returns empty when there is nothing to summarise (e.g. only skipped
// resources).
func buildKindSummaryTable(appAction matching.DiffAction, resources []ResourceSection) string {
	rows := aggregateByKind(appAction, resources)
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("| Kind | Added | Modified | Deleted |\n")
	b.WriteString("|------|-------|----------|---------|\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "| %s — %s | %s | %s | %s |\n",
			row.kind, kindBadge(row),
			joinLabelsMD(row.added), joinLabelsMD(row.modified), joinLabelsMD(row.deleted))
	}
	return b.String()
}

// joinLabelsHTML joins resource labels with <br> for HTML table cells, or
// returns "-" when the bucket is empty.
func joinLabelsHTML(labels []string) string {
	if len(labels) == 0 {
		return "-"
	}
	escaped := make([]string, len(labels))
	for i, l := range labels {
		escaped[i] = htmlEscape(l)
	}
	return strings.Join(escaped, "<br>")
}

// buildKindSummaryTableHTML is the HTML counterpart to buildKindSummaryTable.
func buildKindSummaryTableHTML(appAction matching.DiffAction, resources []ResourceSection) string {
	rows := aggregateByKind(appAction, resources)
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<table class="kind-summary"><thead><tr><th>Kind</th><th>Added</th><th>Modified</th><th>Deleted</th></tr></thead><tbody>` + "\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "<tr><td>%s — %s</td><td>%s</td><td>%s</td><td>%s</td></tr>\n",
			htmlEscape(row.kind), kindBadge(row),
			joinLabelsHTML(row.added), joinLabelsHTML(row.modified), joinLabelsHTML(row.deleted))
	}
	b.WriteString("</tbody></table>\n")
	return b.String()
}

// buildMatchingSections converts AppDiffs to markdown and HTML sections
func buildMatchingSections(diffs []matching.AppDiff, argocdUIURL string) ([]MarkdownSection, []HTMLSection) {
	markdownSections := make([]MarkdownSection, 0, len(diffs))
	htmlSections := make([]HTMLSection, 0, len(diffs))

	for _, d := range diffs {
		appURL := buildAppURLFromDiff(d, argocdUIURL)

		// Convert matching.ResourceDiff → diff.ResourceSection. Carry Kind,
		// APIVersion, Namespace and Name so the renderers can build:
		//   - the per-Kind summary table (badges in Kind column, resource
		//     IDs formatted "namespace/name (apiVersion)" in action columns);
		//   - per-resource headings "#### Kind namespace/name (apiVersion)";
		//   - the "@@ Resource <action>: ... @@" pseudo-headers inside each
		//     diff fence.
		sections := toResourceSections(d)

		markdownSections = append(markdownSections, MarkdownSection{
			appName:     d.PrettyName(),
			filePath:    d.PrettyPath(),
			appURL:      appURL,
			appAction:   d.Action,
			resources:   sections,
			emptyReason: d.EmptyReason,
		})

		htmlSections = append(htmlSections, HTMLSection{
			appName:     d.PrettyName(),
			filePath:    d.PrettyPath(),
			appURL:      appURL,
			appAction:   d.Action,
			resources:   sections,
			emptyReason: d.EmptyReason,
		})
	}

	return markdownSections, htmlSections
}

// toResourceSections converts an app's matching.ResourceDiff list into the
// ResourceSection shape the renderers (and the per-Kind aggregation) use.
// Shared by buildMatchingSections and the JSON builder.
func toResourceSections(d matching.AppDiff) []ResourceSection {
	sections := make([]ResourceSection, len(d.Resources))
	for i, r := range d.Resources {
		sections[i] = ResourceSection{
			Header:       r.Header(),
			Kind:         r.Kind,
			APIVersion:   r.APIVersion,
			Namespace:    r.Namespace,
			Name:         r.Name,
			Content:      r.Content,
			AddedLines:   r.AddedLines,
			DeletedLines: r.DeletedLines,
			IsSkipped:    r.IsSkipped,
		}
	}
	return sections
}

// buildAppURLFromDiff builds the ArgoCD UI URL for an app diff
func buildAppURLFromDiff(d matching.AppDiff, argocdUIURL string) string {
	if argocdUIURL == "" {
		return ""
	}

	appName := d.OldName
	if appName == "" {
		appName = d.NewName
	}

	if appName == "" {
		return ""
	}

	baseURL := strings.TrimRight(argocdUIURL, "/")
	return fmt.Sprintf("%s/applications/%s", baseURL, appName)
}
