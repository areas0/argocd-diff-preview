package diff

// ResourceSection represents a single resource's diff within an app section.
// This is the pkg/diff view of matching.ResourceDiff, avoiding import cycles.
//
// Kind / APIVersion / Namespace / Name / AddedLines / DeletedLines are all
// carried so renderers can build a per-Kind summary table, per-action detail
// groups, and resource headers that include apiVersion without reaching back
// into the matching package.
type ResourceSection struct {
	Header       string // e.g. "Kind namespace/name (apiVersion)" — prebuilt, used as the `#### …` heading
	Kind         string // Kubernetes Kind of the target-side (or base-side for deletions) resource
	APIVersion   string // e.g. "apps/v1", "argoproj.io/v1alpha1"
	Namespace    string
	Name         string
	Content      string // diff text with +/-/space prefixes
	AddedLines   int
	DeletedLines int
	IsSkipped    bool // true if resource matched an ignore rule
}
