package diff

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/dag-andersen/argocd-diff-preview/pkg/extract"
	gitt "github.com/dag-andersen/argocd-diff-preview/pkg/git"
	"github.com/dag-andersen/argocd-diff-preview/pkg/matching"
)

// updateJSONGolden rewrites testdata/json/*.golden.json from the current output:
//
//	go test ./pkg/diff/ -run TestJSONReport_Golden -update-json-golden
var updateJSONGolden = flag.Bool("update-json-golden", false, "rewrite pkg/diff/testdata/json golden files")

// fixedNow is the injected clock for every golden file, so they never contain
// the real time.
var fixedNow = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

var fixedStats = StatsInfo{FullDuration: 134*time.Second + 400*time.Millisecond, ApplicationCount: 82}

// jsonSchemaPath is the published contract the output is validated against.
const jsonSchemaPath = "../../docs/diff.schema.json"

func compileJSONSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	abs, err := filepath.Abs(jsonSchemaPath)
	if err != nil {
		t.Fatalf("schema path: %v", err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	sch, err := c.Compile(abs)
	if err != nil {
		t.Fatalf("failed to compile %s: %v", jsonSchemaPath, err)
	}
	return sch
}

func validateAgainstSchema(t *testing.T, sch *jsonschema.Schema, data []byte) error {
	t.Helper()
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	return sch.Validate(inst)
}

// jsonGoldenCases covers each shape the UI has to render.
func jsonGoldenCases() []struct {
	name     string
	diffs    []matching.AppDiff
	warnings []extract.Warning
} {
	return []struct {
		name     string
		diffs    []matching.AppDiff
		warnings []extract.Warning
	}{
		{
			// Modified app: one modified, one added and one deleted resource,
			// plus a skipped and a zero-line resource that must be omitted.
			name: "modified_app",
			diffs: []matching.AppDiff{{
				OldName: "web", NewName: "web",
				OldSourcePath: "apps/web.yaml", NewSourcePath: "apps/web.yaml",
				Action:     matching.ActionModified,
				AddedLines: 3, DeletedLines: 2,
				Resources: []matching.ResourceDiff{
					{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "web", Name: "web",
						Content: "   spec:\n-    replicas: 1\n+    replicas: 3\n", AddedLines: 1, DeletedLines: 1},
					{Kind: "ConfigMap", APIVersion: "v1", Namespace: "web", Name: "web-env",
						Content: "+apiVersion: v1\n+kind: ConfigMap\n", AddedLines: 2},
					{Kind: "Service", APIVersion: "v1", Namespace: "web", Name: "web-old",
						Content: "-apiVersion: v1\n", DeletedLines: 1},
					{Kind: "Secret", APIVersion: "v1", Namespace: "web", Name: "ignored",
						Content: "", IsSkipped: true},
					{Kind: "ServiceAccount", APIVersion: "v1", Namespace: "web", Name: "noop"},
				},
			}},
			warnings: []extract.Warning{{
				AppId: "broken-app", AppName: "broken-app", SourcePath: "apps/broken.yaml",
				Branch: gitt.Target, Message: "failed to render: <helm> template error & more",
			}},
		},
		{
			name: "added_app",
			diffs: []matching.AppDiff{{
				NewName: "new-app", NewSourcePath: "apps/new.yaml",
				Action: matching.ActionAdded, AddedLines: 2,
				Resources: []matching.ResourceDiff{
					{Kind: "Namespace", APIVersion: "v1", Name: "new-app",
						Content: "+apiVersion: v1\n+kind: Namespace\n", AddedLines: 2},
				},
			}},
		},
		{
			name: "deleted_app",
			diffs: []matching.AppDiff{{
				OldName: "gone", OldSourcePath: "apps/gone.yaml",
				Action: matching.ActionDeleted, DeletedLines: 1,
				Resources: []matching.ResourceDiff{
					{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "gone", Name: "gone",
						Content: "-kind: Deployment\n", DeletedLines: 1},
				},
			}},
		},
		{
			// Renamed app (oldName) holding a renamed resource (old* fields).
			name: "renamed_resource",
			diffs: []matching.AppDiff{{
				OldName: "api-v1", NewName: "api-v2",
				OldSourcePath: "apps/api.yaml", NewSourcePath: "apps/api.yaml",
				Action: matching.ActionModified, AddedLines: 1, DeletedLines: 1,
				Resources: []matching.ResourceDiff{
					{Kind: "Deployment", OldKind: "StatefulSet",
						APIVersion: "apps/v1", OldAPIVersion: "apps/v1beta2",
						Namespace: "api", OldNamespace: "legacy",
						Name: "api", OldName: "api-old",
						Content: "-  name: api-old\n+  name: api\n", AddedLines: 1, DeletedLines: 1},
				},
			}},
		},
		{
			// --hide-deleted-app-diff empties a deleted app's resources.
			name: "hidden_diff",
			diffs: []matching.AppDiff{{
				OldName: "retired", OldSourcePath: "apps/retired.yaml",
				Action: matching.ActionDeleted, EmptyReason: matching.EmptyReasonHiddenDiff,
			}},
		},
		{
			// Root modified, one child of that root, and one child whose
			// parent is unchanged (so absent from apps).
			name: "app_of_apps_child",
			diffs: []matching.AppDiff{
				{
					OldName: "root", NewName: "root",
					OldSourcePath: "clusters/prod/root.yaml", NewSourcePath: "clusters/prod/root.yaml",
					Action: matching.ActionModified, AddedLines: 1, DeletedLines: 1,
					Resources: []matching.ResourceDiff{
						{Kind: "Application", APIVersion: "argoproj.io/v1alpha1", Namespace: "argocd", Name: "child-a",
							Content: "-    targetRevision: 1.0.0\n+    targetRevision: 1.1.0\n", AddedLines: 1, DeletedLines: 1},
					},
				},
				{
					OldName: "child-a", NewName: "child-a",
					OldSourcePath: "parent: root", NewSourcePath: "parent: root",
					ParentName: "root",
					Action:     matching.ActionModified, AddedLines: 1, DeletedLines: 1,
					Resources: []matching.ResourceDiff{
						{Kind: "Deployment", APIVersion: "apps/v1", Namespace: "a", Name: "a",
							Content: "-        image: a:1.0.0\n+        image: a:1.1.0\n", AddedLines: 1, DeletedLines: 1},
					},
				},
				{
					NewName: "grandchild", NewSourcePath: "parent: unchanged-mid (appset: mid-set)",
					ParentName: "unchanged-mid",
					Action:     matching.ActionAdded, AddedLines: 1,
					Resources: []matching.ResourceDiff{
						{Kind: "ConfigMap", APIVersion: "v1", Namespace: "g", Name: "g",
							Content: "+kind: ConfigMap\n", AddedLines: 1},
					},
				},
			},
		},
		{
			// App that renders nothing.
			name: "empty_app",
			diffs: []matching.AppDiff{{
				NewName: "empty", NewSourcePath: "apps/empty.yaml",
				Action: matching.ActionAdded, EmptyReason: matching.EmptyReasonNoResources,
			}},
		},
	}
}

func TestJSONReport_Golden(t *testing.T) {
	sch := compileJSONSchema(t)

	for _, tc := range jsonGoldenCases() {
		t.Run(tc.name, func(t *testing.T) {
			report := buildJSONReport("prod-stateless-aks", tc.diffs, fixedStats, tc.warnings, fixedNow)
			got, err := marshalJSONReport(report)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}

			if err := validateAgainstSchema(t, sch, got); err != nil {
				t.Fatalf("output does not match %s: %v\n%s", jsonSchemaPath, err, got)
			}

			assertTotalsMatchMarkdownSummary(t, report, tc.diffs)

			goldenPath := filepath.Join("testdata", "json", tc.name+".golden.json")
			if *updateJSONGolden {
				if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(goldenPath)
			if err != nil {
				t.Fatalf("missing golden file (run with -update-json-golden): %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("diff.json mismatch for %s\n--- got ---\n%s\n--- want ---\n%s", tc.name, got, want)
			}
		})
	}
}

var (
	summaryTotalRe   = regexp.MustCompile(`Total: (\d+) apps changed`)
	summaryAppRe     = regexp.MustCompile(`(?m)^(Added|Deleted|Modified) \((\d+)\):$`)
	summaryRecapRe   = regexp.MustCompile(`(?m)^  (Added|Deleted|Modified): (\d+)$`)
	summaryCountsMap = func(re *regexp.Regexp, s string) map[string]int {
		out := map[string]int{}
		for _, m := range re.FindAllStringSubmatch(s, -1) {
			n, _ := strconv.Atoi(m[2])
			out[m[1]] = n
		}
		return out
	}
)

// assertTotalsMatchMarkdownSummary parses the diff.md summary built from the
// same diffs and checks that the JSON totals report the same numbers.
func assertTotalsMatchMarkdownSummary(t *testing.T, report JSONReport, diffs []matching.AppDiff) {
	t.Helper()
	summary := buildSummary(diffs)

	apps := report.Totals.Apps
	if m := summaryTotalRe.FindStringSubmatch(summary); m != nil {
		total, _ := strconv.Atoi(m[1])
		if total != apps.Added+apps.Modified+apps.Deleted {
			t.Errorf("app total: md=%d json=%+v", total, apps)
		}
	}
	appCounts := summaryCountsMap(summaryAppRe, summary)
	if appCounts["Added"] != apps.Added || appCounts["Modified"] != apps.Modified || appCounts["Deleted"] != apps.Deleted {
		t.Errorf("app counts: md=%v json=%+v", appCounts, apps)
	}
	res := report.Totals.Resources
	recap := summaryCountsMap(summaryRecapRe, summary)
	if recap["Added"] != res.Added || recap["Modified"] != res.Modified || recap["Deleted"] != res.Deleted {
		t.Errorf("resource recap: md=%v json=%+v", recap, res)
	}

	// Per-kind counts must add up to the resource totals.
	var kAdded, kModified, kDeleted int
	for _, a := range report.Apps {
		for _, k := range a.Kinds {
			kAdded += k.Added
			kModified += k.Modified
			kDeleted += k.Deleted
		}
	}
	if kAdded != res.Added || kModified != res.Modified || kDeleted != res.Deleted {
		t.Errorf("kinds sum (%d/%d/%d) != resource totals %+v", kAdded, kModified, kDeleted, res)
	}
}

func TestJSONReport_SchemaRejectsUnknownStatus(t *testing.T) {
	sch := compileJSONSchema(t)
	report := buildJSONReport("t", jsonGoldenCases()[1].diffs, fixedStats, nil, fixedNow)
	report.Apps[0].Status = "unchanged"
	data, err := marshalJSONReport(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateAgainstSchema(t, sch, data); err == nil {
		t.Fatal("schema accepted status 'unchanged'; enum is not enforced")
	}
}

func TestJSONReport_EmptyRunHasArrays(t *testing.T) {
	report := buildJSONReport("t", nil, StatsInfo{}, nil, fixedNow)
	data, err := marshalJSONReport(report)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"warnings", "apps"} {
		if string(raw[key]) != "[]" {
			t.Errorf("%s = %s, want []", key, raw[key])
		}
	}
	if err := validateAgainstSchema(t, compileJSONSchema(t), data); err != nil {
		t.Fatalf("empty run does not match schema: %v", err)
	}
}

func TestJSONReport_DiffNeverTruncated(t *testing.T) {
	big := bytes.Repeat([]byte("+x: y\n"), 50000)
	diffs := []matching.AppDiff{{
		NewName: "big", NewSourcePath: "big.yaml", Action: matching.ActionAdded, AddedLines: 50000,
		Resources: []matching.ResourceDiff{{Kind: "ConfigMap", APIVersion: "v1", Name: "big", Content: string(big), AddedLines: 50000}},
	}}
	report := buildJSONReport("t", diffs, fixedStats, nil, fixedNow)
	if got, want := len(report.Apps[0].Resources[0].Diff), len(big)-1; got != want {
		t.Fatalf("diff length %d, want %d (only the trailing newline trimmed)", got, want)
	}
}

// generatePreviewApp builds a one-resource ExtractedApp for GeneratePreview tests.
func generatePreviewApp(name, path, parent string, branch gitt.BranchType, replicas int64) extract.ExtractedApp {
	dep := unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   map[string]any{"name": name, "namespace": "default"},
		"spec":       map[string]any{"replicas": replicas},
	}}
	app := extract.CreateExtractedApp(name, name, path, []unstructured.Unstructured{dep}, branch)
	app.ParentName = parent
	return app
}

// TestGeneratePreview_JSONOutput runs the real pipeline twice: diff.md and
// diff.html must be byte-identical with and without --json-output, and
// diff.json only exists when the flag is set.
func TestGeneratePreview_JSONOutput(t *testing.T) {
	base := []extract.ExtractedApp{
		generatePreviewApp("root", "clusters/root.yaml", "", gitt.Base, 1),
		generatePreviewApp("child", "parent: root", "root", gitt.Base, 1),
	}
	target := []extract.ExtractedApp{
		generatePreviewApp("root", "clusters/root.yaml", "", gitt.Target, 2),
		generatePreviewApp("child", "parent: root", "root", gitt.Target, 3),
	}
	ignore := ""

	run := func(jsonOutput bool) string {
		dir := t.TempDir()
		_, err := GeneratePreview("title", dir,
			gitt.NewBranch("main", gitt.Base), gitt.NewBranch("pr", gitt.Target),
			base, target, &ignore, 3, 0, false,
			StatsInfo{ApplicationCount: 2}, SelectionInfo{}, "", nil, nil, jsonOutput)
		if err != nil {
			t.Fatalf("GeneratePreview(json=%t): %v", jsonOutput, err)
		}
		return dir
	}
	without, with := run(false), run(true)

	for _, f := range []string{"diff.md", "diff.html"} {
		a, errA := os.ReadFile(filepath.Join(without, f))
		b, errB := os.ReadFile(filepath.Join(with, f))
		if errA != nil || errB != nil {
			t.Fatalf("read %s: %v %v", f, errA, errB)
		}
		if !bytes.Equal(a, b) {
			t.Errorf("%s differs when --json-output is set", f)
		}
	}
	if _, err := os.Stat(filepath.Join(without, "diff.json")); !os.IsNotExist(err) {
		t.Errorf("diff.json written without --json-output (err=%v)", err)
	}

	data, err := os.ReadFile(filepath.Join(with, "diff.json"))
	if err != nil {
		t.Fatalf("diff.json not written: %v", err)
	}
	if err := validateAgainstSchema(t, compileJSONSchema(t), data); err != nil {
		t.Fatalf("diff.json does not match schema: %v", err)
	}
	var report JSONReport
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	parents := map[string]string{}
	for _, a := range report.Apps {
		parents[a.Name] = a.Parent
		if a.Parent == "" && a.SourcePath == "" {
			t.Errorf("root %s has no sourcePath", a.Name)
		}
		if a.Parent != "" && a.SourcePath != "" {
			t.Errorf("child %s should not carry sourcePath, got %q", a.Name, a.SourcePath)
		}
	}
	if parents["child"] != "root" || parents["root"] != "" {
		t.Errorf("parent links wrong: %v", parents)
	}
}
