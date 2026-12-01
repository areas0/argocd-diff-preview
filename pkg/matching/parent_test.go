package matching

import (
	"testing"

	"github.com/dag-andersen/argocd-diff-preview/pkg/extract"
)

// TestGenerateAppDiff_ParentName checks how the app-of-apps parent link is
// carried into AppDiff: the target branch wins (even when it is empty, i.e.
// the app became a root), and deleted apps fall back to the base value.
func TestGenerateAppDiff_ParentName(t *testing.T) {
	deployment := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
spec:
  replicas: 1`
	deploymentV2 := deployment + "\n  paused: true"

	withParent := func(app extract.ExtractedApp, parent string) *extract.ExtractedApp {
		app.ParentName = parent
		return &app
	}

	cases := []struct {
		name string
		pair Pair
		want string
	}{
		{"added child", Pair{Target: withParent(makeAppFromYAML(t, "web", "web", deployment), "root")}, "root"},
		{"deleted child", Pair{Base: withParent(makeAppFromYAML(t, "web", "web", deployment), "root")}, "root"},
		{"moved to new parent", Pair{
			Base:   withParent(makeAppFromYAML(t, "web", "web", deployment), "old-root"),
			Target: withParent(makeAppFromYAML(t, "web", "web", deploymentV2), "new-root"),
		}, "new-root"},
		{"child became root", Pair{
			Base:   withParent(makeAppFromYAML(t, "web", "web", deployment), "old-root"),
			Target: withParent(makeAppFromYAML(t, "web", "web", deploymentV2), ""),
		}, ""},
		{"root", Pair{Target: withParent(makeAppFromYAML(t, "web", "web", deployment), "")}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := generateAppDiff(tc.pair, 3, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if d.ParentName != tc.want {
				t.Errorf("ParentName = %q, want %q", d.ParentName, tc.want)
			}
		})
	}
}
