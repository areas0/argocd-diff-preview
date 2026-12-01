package extract

import "github.com/dag-andersen/argocd-diff-preview/pkg/git"

// Warning describes a non-fatal rendering failure for a single application.
// The extract packages collect Warnings when the caller sets
// renderErrorsAsWarnings=true (wired from --render-errors-as-warnings) so
// that one failing app does not abort the whole run; the final diff output
// lists the failures in a dedicated section instead.
type Warning struct {
	AppId      string
	AppName    string
	SourcePath string
	Branch     git.BranchType
	Message    string
}
