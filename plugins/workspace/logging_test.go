//go:build unix

package workspace

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/runlog"
)

func TestWorkspaceRunLog(t *testing.T) {
	for _, tc := range []struct {
		name, command, source, outcome string
		exit                           int
		save                           bool
	}{
		{"detailed", "plan", "agent", "CHANGES", 2, true},
		{"unchanged", "apply", "cli", "NO_CHANGE", 0, true},
		{"unchanged-plan", "plan", "cli", "NO_CHANGE", 0, true},
		{"unchanged-export", "plan", "cli", "NO_CHANGE", 0, true},
		{"plan-error", "plan", "cli", "FAILED", 1, true},
		{"init-error", "plan", "cli", "FAILED", 7, true},
		{"no-json", "plan", "cli", "CHANGES", 2, false},
		{"html-only", "plan", "cli", "CHANGES", 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("PATH", root)
			t.Setenv("CODEX_THREAD_ID", "")
			t.Setenv("CODEX_TOOL_CALL_ID", "")
			if tc.source == "agent" {
				t.Setenv("CODEX_TOOL_CALL_ID", "test")
			}
			t.Setenv("FIXTURE_CASE", tc.name)
			stub := `#!/bin/sh
case "$2" in
 init) if [ "$FIXTURE_CASE" = init-error ]; then exit 7; fi ;;
 plan)
   case "$FIXTURE_CASE" in
     unchanged*) case " $* " in *" -detailed-exitcode "*) exit 0;; *) exit 8;; esac ;;
     plan-error) exit 1 ;;
     *) exit 2 ;;
   esac ;;
 show) echo '{"planned_values":{},"resource_changes":[{"address":"terraform_data.example","change":{"actions":["delete","create"]}}]}' ;;
 *) exit 9 ;;
esac
exit 0`
			if err := os.WriteFile(filepath.Join(root, "terraform"), []byte(stub), 0700); err != nil {
				t.Fatal(err)
			}
			a, err := core.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			a.RunLog.Enabled = true
			a.PlanAudit.SaveJSON = tc.save
			req := Request{Op: tc.command, Units: []Unit{{"base", "demo", ""}}}
			if tc.command == "plan" {
				req.Args = []string{"-detailed-exitcode"}
			}
			if tc.name == "html-only" {
				req.Args = append(req.Args, "-out="+filepath.Join(root, "plan.tfplan"))
			}
			if tc.name == "unchanged-export" {
				req.Args = []string{"--save-plan"}
			}
			if code := ExitCode(execute(a, req, nil, io.Discard, io.Discard)); code != tc.exit {
				t.Fatal(code)
			}
			dir := filepath.Join(root, "tf/tmp/plans")
			if tc.outcome == "NO_CHANGE" {
				files, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				if tc.name == "unchanged-export" {
					if len(files) != 2 || !strings.HasSuffix(files[0].Name(), ".tfplan") || !strings.HasSuffix(files[1].Name(), ".txt") {
						t.Fatalf("expected only requested exports: %v", files)
					}
				} else if len(files) != 0 {
					t.Fatalf("unexpected audit files: %v", files)
				}
			}
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			rows, err := runlog.Read(a, 1, "", runlog.Filter{})
			if err != nil || len(rows) != 1 {
				t.Fatal(err, len(rows))
			}
			r := rows[0]
			d := r.DurationMS
			if r.Source != tc.source || r.ExitCode != tc.exit || r.Outcome != tc.outcome || d.Init == nil || d.Apply != nil || (d.Plan == nil) != (tc.exit == 7) {
				t.Fatalf("incorrect event: %+v", r)
			}
			if tc.name == "html-only" {
				if r.PlanID != "" || r.ReviewID == "" || r.Changes == nil {
					t.Fatal("missing HTML-only reference")
				}
				return
			}
			audited := tc.save && tc.outcome == "CHANGES"
			if !audited && r.ReviewID != "" {
				t.Fatal("unexpected review ID")
			}
			if (r.Changes != nil) != audited || (r.PlanID != "") != audited || (d.Show != nil) != audited {
				t.Fatalf("incorrect audit metadata: %+v", r)
			}
			if audited && (len(r.Changes.Replace) == 1) != (tc.exit == 2) {
				t.Fatal(r.Changes)
			}
			if tc.name == "detailed" && r.Changes.Replace[0] != "terraform_data.example" {
				t.Fatal(r.Verbose())
			}
		})
	}
}

func TestApplyApprovalGuard(t *testing.T) {
	for _, flag := range []string{"-auto-approve", "--auto-approve=true"} {
		env := map[string]string{"TF_POLICY_BLOCK_AUTO_APPROVE": "0"}
		if guard("apply", []string{flag}, env, false) == nil {
			t.Fatal("accepted automatic approval")
		}
		for _, key := range []string{"TF_CLI_ARGS", "TF_CLI_ARGS_apply"} {
			env[key] = flag
			if guard("apply", nil, env, false) == nil {
				t.Fatal("accepted automatic approval through " + key)
			}
			delete(env, key)
		}
	}
}

func TestApplyResults(t *testing.T) {
	for _, mode := range []string{"partial", "failed", "cancel", "native"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("PATH", root)
			t.Setenv("MODE", mode)
			stub := `#!/bin/sh
case "$*" in *auto-approve*) exit 91;; esac
case "$2" in
 init) exit 0;;
 show) echo '{"planned_values":{},"resource_changes":[{"address":"terraform_data.a","change":{"actions":["create"]}},{"address":"terraform_data.b","change":{"actions":["update"]}},{"address":"terraform_data.c","change":{"actions":["delete"]}}]}';;
 apply)
 if [ "$MODE" = native ]; then
  case "$*" in *-json*) exit 92;; esac
  read answer
  [ "$answer" = yes ] || exit 93
  exit 0
 fi
 [ "$3" = "-json" ] || exit 94
 if [ "$MODE" != failed ]; then echo '{"type":"apply_complete","hook":{"resource":{"addr":"terraform_data.a"},"action":"create","id_value":"PRIVATE"}}'; fi
 echo '{"type":"apply_start","hook":{"resource":{"addr":"terraform_data.b"},"action":"update"}}'
 if [ "$MODE" = cancel ]; then exit 130; fi
 echo '{"type":"apply_errored","hook":{"resource":{"addr":"terraform_data.b"},"action":"update"}}'
 exit 1;;
 *) exit 95;;
esac`
			if err := os.WriteFile(filepath.Join(root, "terraform"), []byte(stub), 0700); err != nil {
				t.Fatal(err)
			}
			a, err := core.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			a.RunLog.Enabled = true
			a.PlanAudit.SaveJSON = mode != "native"
			req := Request{Op: "apply", Units: []Unit{{"base", "demo", ""}}}
			if mode != "native" {
				path := filepath.Join(root, "demo.tfplan")
				if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
				req.Args = []string{path}
			}
			in, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			if _, err := io.WriteString(w, "yes\n"); err != nil {
				t.Fatal(err)
			}
			w.Close()
			code := ExitCode(execute(a, req, in, io.Discard, io.Discard))
			rows, err := runlog.Read(a, 1, "", runlog.Filter{})
			if err != nil || len(rows) != 1 {
				t.Fatal(err, len(rows))
			}
			r := rows[0]
			want := map[string]string{"native": "APPLIED", "partial": "PARTIAL", "cancel": "CANCELLED", "failed": "FAILED"}[mode]
			expected := map[string]int{"partial": 1, "failed": 1, "cancel": 130}[mode]
			if code != expected || r.ExitCode != code || r.Outcome != want {
				t.Fatal(code, r.Verbose())
			}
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
