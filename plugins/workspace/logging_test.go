//go:build unix

package workspace

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/testutil"
	"github.com/newbmiao/tfgo/plugins/runlog"
)

func stubTerraform(t *testing.T, script string) *core.App {
	t.Helper()
	root := t.TempDir()
	t.Setenv("PATH", root)
	testutil.Write(t, filepath.Join(root, "terraform"), script, 0700)
	a := testutil.Open(t, root)
	a.RunLog.Enabled = true
	return a
}

func runLogged(t *testing.T, a *core.App, req Request, in io.Reader, exit int, outcome string) runlog.Row {
	t.Helper()
	if code := ExitCode(execute(a, req, in, io.Discard, io.Discard)); code != exit {
		t.Fatalf("exit %d, want %d", code, exit)
	}
	dir := filepath.Join(a.Name(), "tf/tmp/plans")
	if outcome == "NO_CHANGE" {
		checkPlanFiles(t, dir, slices.Contains(req.Args, "--save-plan"))
	}
	// The log must remain useful after plan retention expires.
	testutil.Must(t, os.RemoveAll(dir))
	rows, err := runlog.Read(a, 1, "", runlog.Filter{})
	testutil.Must(t, err)
	if len(rows) != 1 || rows[0].ExitCode != exit || rows[0].Outcome != outcome {
		t.Fatalf("want %s (%d), got %+v", outcome, exit, rows)
	}
	return rows[0]
}

func TestWorkspaceRunLog(t *testing.T) {
	for _, tc := range []struct {
		name, command, flags, source, fixture, outcome string
		exit                                           int
		save                                           bool
	}{
		{"detailed", "plan", "-detailed-exitcode", "agent", "changes", "CHANGES", 2, true},
		{"unchanged", "apply", "", "cli", "empty", "NO_CHANGE", 0, true},
		{"unchanged-plan", "plan", "-detailed-exitcode", "cli", "empty", "NO_CHANGE", 0, true},
		{"unchanged-export", "plan", "--save-plan", "cli", "empty", "NO_CHANGE", 0, true},
		{"plan-error", "apply", "", "cli", "plan-error", "FAILED", 1, true},
		{"init-error", "plan", "-detailed-exitcode", "cli", "init-error", "FAILED", 7, true},
		{"show-error", "plan", "-detailed-exitcode", "cli", "show-error", "FAILED", 2, true},
		{"no-json", "plan", "-detailed-exitcode", "cli", "changes", "CHANGES", 2, false},
		{"html-only", "plan", "-detailed-exitcode -out=plan.tfplan", "cli", "changes", "CHANGES", 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CODEX_THREAD_ID", "")
			t.Setenv("CODEX_TOOL_CALL_ID", "")
			if tc.source == "agent" {
				t.Setenv("CODEX_TOOL_CALL_ID", "test")
			}
			t.Setenv("PLAN_FIXTURE", tc.fixture)
			stub := `#!/bin/sh
case "$2" in
 init) if [ "$PLAN_FIXTURE" = init-error ]; then exit 7; fi ;;
 plan)
   case "$PLAN_FIXTURE" in
     empty) case " $* " in *" -detailed-exitcode "*) exit 0;; *) exit 8;; esac ;;
     plan-error) exit 1 ;;
     *) exit 2 ;;
   esac ;;
 show) if [ "$PLAN_FIXTURE" = show-error ]; then exit 2; fi; echo '{"planned_values":{},"resource_changes":[{"address":"terraform_data.example","change":{"actions":["delete","create"]}}]}' ;;
 *) exit 9 ;;
esac
exit 0`
			a := stubTerraform(t, stub)
			root := a.Name()
			a.PlanAudit.SaveJSON = tc.save
			req := Request{Op: tc.command, Args: strings.Fields(tc.flags), Units: []Unit{{"base", "demo", ""}}}
			testutil.Must(t, os.MkdirAll(filepath.Join(root, "base", "demo"), 0700))
			r := runLogged(t, a, req, nil, tc.exit, tc.outcome)
			d := r.DurationMS
			if r.Source != tc.source || d.Init == nil || d.Apply != nil || (d.Plan == nil) != (tc.fixture == "init-error") {
				t.Fatalf("incorrect event: %+v", r)
			}
			if slices.Contains(req.Args, "-out=plan.tfplan") {
				if r.PlanID != "" || r.ReviewID == "" || r.Changes == nil {
					t.Fatal("missing HTML-only reference")
				}
				return
			}
			audited := tc.save && tc.outcome == "CHANGES"
			if !audited && r.ReviewID != "" {
				t.Fatal("unexpected review ID")
			}
			if (r.Changes != nil) != audited || (r.PlanID != "") != audited || (d.Show != nil) != (audited || tc.fixture == "show-error") {
				t.Fatalf("incorrect audit metadata: %+v", r)
			}
			if audited && !slices.Equal(r.Changes.Replace, []string{"terraform_data.example"}) {
				t.Fatal(r.Verbose())
			}
		})
	}
}

func checkPlanFiles(t *testing.T, dir string, exported bool) {
	t.Helper()
	files, err := os.ReadDir(dir)
	testutil.Must(t, err)
	var got, want []string
	for _, f := range files {
		got = append(got, filepath.Ext(f.Name()))
	}
	if exported {
		want = []string{".tfplan", ".txt"}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("exports %v, want %v", got, want)
	}
}

func TestPlanExportWriteFailure(t *testing.T) {
	a := stubTerraform(t, "#!/bin/sh\necho changes\nexit 2\n")
	x := execution{app: a, dir: a.Name(), out: testutil.FailMessage("changes"), errOut: io.Discard}
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.tfplan")
	opts := planOptions{export: true}
	if err := x.createPlan(path, opts); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected output failure despite exit 2, got %v", err)
	}
	checkPlanFiles(t, dir, false)
	report := filepath.Join(dir, "plan.txt")
	testutil.Write(t, report, "original", 0600)
	if err := x.createPlan(path, opts); !errors.Is(err, os.ErrExist) || exists(path) || testutil.Read(t, report) != "original" {
		t.Fatal("export collision must preserve the original report and release the plan", err)
	}
}

func TestReviewOutputFailure(t *testing.T) {
	a := stubTerraform(t, "#!/bin/sh\necho '{\"planned_values\":{},\"resource_changes\":[]}'\n")
	root := a.Name()
	const id = "0123456789ab"
	testutil.Write(t, filepath.Join(root, id+".plan.json"), "", 0600) // Force an audit file collision.
	for _, tc := range []struct {
		message     testutil.FailMessage
		save, gated bool
	}{
		{"Unable to save audit JSON", true, false},
		{"Plan review:", false, false},
		{"Warning: policy denials", false, true},
	} {
		a.PlanAudit.SaveJSON = tc.save
		x := execution{app: a, dir: root, errOut: tc.message, env: map[string]string{"TF_CONFTEST_SKIP": "1"}}
		if _, err := x.reviewPlan("saved", filepath.Join(root, "plan"), id, tc.gated); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("%s: expected closed pipe, got %v", tc.message, err)
		}
	}
}

func TestApplyApprovalGuard(t *testing.T) {
	a := testutil.Open(t, t.TempDir())
	for _, flag := range []string{"-auto-approve", "--auto-approve=true"} {
		x := execution{app: a, env: map[string]string{"TF_POLICY_BLOCK_AUTO_APPROVE": "0"}}
		if x.checkFlags(&Request{Op: "apply", Args: []string{flag}}) == nil {
			t.Errorf("accepted %s on the command line", flag)
		}
		for _, key := range []string{"TF_CLI_ARGS", "TF_CLI_ARGS_apply", "TF_CLI_ARGS_plan"} {
			x.env[key] = flag
			if x.checkFlags(&Request{Op: "apply"}) == nil {
				t.Errorf("accepted %s via %s", flag, key)
			}
			delete(x.env, key)
		}
	}
}

func TestApplyResults(t *testing.T) {
	for _, tc := range []struct {
		mode, outcome string
		exit          int
	}{
		{"partial", "PARTIAL", 1}, {"failed", "FAILED", 1}, {"cancel", "CANCELLED", 130}, {"native", "APPLIED", 0},
		{"native-error", "FAILED", 2},
	} {
		mode := tc.mode
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MODE", mode)
			stub := `#!/bin/sh
case "$*" in *auto-approve*) exit 91;; esac
case "$2" in
 init) exit 0;;
 show) echo '{"planned_values":{},"resource_changes":[{"address":"terraform_data.a","change":{"actions":["create"]}},{"address":"terraform_data.b","change":{"actions":["update"]}},{"address":"terraform_data.c","change":{"actions":["delete"]}}]}';;
 apply)
 if [ "$MODE" = native-error ]; then exit 2; fi
 if [ "$MODE" = native ]; then
  case "$*" in *-json*) exit 92;; esac
  read answer
  [ "$answer" = yes ] || exit 93
  exit 0
 fi
 [ "$3" = "-json" ] || exit 94
 case " $* " in *" -json=false "*) exit 96;; esac
 if [ "$MODE" != failed ]; then echo '{"type":"apply_complete","hook":{"resource":{"addr":"terraform_data.a"},"action":"create","id_value":"PRIVATE"}}'; fi
 echo '{"type":"apply_start","hook":{"resource":{"addr":"terraform_data.b"},"action":"update"}}'
 if [ "$MODE" = cancel ]; then exit 130; fi
 echo '{"type":"apply_errored","hook":{"resource":{"addr":"terraform_data.b"},"action":"update"}}'
 exit 1;;
 *) exit 95;;
esac`
			a := stubTerraform(t, stub)
			root := a.Name()
			a.PlanAudit.SaveJSON = !strings.HasPrefix(mode, "native")
			req := Request{Op: "apply", Units: []Unit{{"base", "demo", ""}}}
			if mode == "native-error" {
				req.Args = []string{"-detailed-exitcode"}
			} else if a.PlanAudit.SaveJSON {
				path := filepath.Join(root, "demo.tfplan")
				testutil.Write(t, path, "fixture", 0600)
				req.Args = []string{path}
				if mode == "partial" {
					req.Args = append([]string{"-json=false"}, req.Args...)
				}
			}
			// init and apply inherit the same descriptor. A piped reader can be drained by init.
			input := filepath.Join(root, "answer")
			testutil.Write(t, input, "yes\n", 0600)
			in, err := os.Open(input)
			testutil.Must(t, err)
			defer core.CloseReader(in)
			r := runLogged(t, a, req, in, tc.exit, tc.outcome)
			if mode == "native" && len(r.Execution) != 0 {
				t.Fatal(r)
			}
			if mode == "partial" && (!strings.Contains(r.Text(), "Apply ✓1 ✗1 ○1") || !strings.Contains(r.Verbose(), "FAILED update terraform_data.b") || !strings.Contains(r.Verbose(), "NOT_STARTED delete terraform_data.c")) {
				t.Fatal(r.Verbose())
			}
			if mode == "cancel" && r.Execution.Summary() != "✓1 ?2" {
				t.Fatal(r.Verbose())
			}
		})
	}
}
