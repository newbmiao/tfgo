// CLI fixtures run in disposable checkouts. Every external infrastructure
// tool is a recording stub. No provider, backend or login is available here.
package parity

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T, src, root string) {
	t.Helper()
	for _, mask := range []string{"tf/customize/config.yaml", "tf/customize/policies/*.rego"} {
		paths, _ := filepath.Glob(filepath.Join(src, mask))
		for _, p := range paths {
			name, _ := filepath.Rel(src, p)
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(root, name), string(b))
		}
	}
	for _, name := range []string{"main.tf", "backend.hcl"} {
		data, err := os.ReadFile("../testdata/base/demo/" + name)
		if err != nil {
			t.Fatal(err)
		}
		write(t, root+"/base/demo/"+name, string(data))
	}
	for _, s := range []string{"base/platform", "infra/web", "infra/job"} {
		write(t, root+"/"+s+"/main.tf", "resource \"terraform_data\" \"sample\" { input = 1 }\noutput \"sample\" { value = 1 }\n")
		if strings.HasPrefix(s, "base") {
			write(t, root+"/"+s+"/backend.hcl", "")
			continue
		}
		for _, v := range []string{"uat", "prod", "staging"} {
			write(t, root+"/"+s+"/config/"+v+"/backend.hcl", "")
			write(t, root+"/"+s+"/config/"+v+"/terraform.auto.tfvars", "")
		}
	}
	write(t, root+"/bin/terraform", `#!/bin/bash
printf '%s\n' "$*" >>"$TRACE"
case "$2" in
 init) if [ -n "${INIT_NOISE:-}" ]; then echo INIT_NOISE; fi; exit "${INIT_EXIT:-0}" ;;
 plan)
  if [ -n "${CHECK_DEFAULTS:-}" ]; then echo "defaults=$TF_CLI_ARGS_plan" >>"$TRACE"; fi
  code=0
  for a in "$@"; do
    case "$a" in
      -out=*) echo fake > "${a#-out=}" ;;
      -detailed-exitcode) code=${PLAN_EXIT:-2} ;;
    esac
  done
  echo 'Plan: 1 to add, 0 to change, 0 to destroy.'
  exit "$code" ;;
 show) echo '{"planned_values":{},"resource_changes":[{"address":"terraform_data.sample","type":"terraform_data","change":{"actions":["create"],"after":{"name":"example"}}}]}' ;;
 output) echo '{"sample":1}' ;;
 state)
  if [ -n "${INIT_NOISE:-}" ]; then sleep 0.55; echo fixture-diagnostic >&2; echo 'terraform_data.sample[3]'; exit 0; fi
  echo terraform_data.sample ;;
 apply)
  case " $* " in
   *" -json "*) echo '{"type":"apply_complete","hook":{"resource":{"addr":"terraform_data.sample"},"action":"create"}}' ;;
  esac
  exit "${APPLY_EXIT:-0}" ;;
esac
`)
	write(t, root+"/bin/conftest", `#!/bin/bash
if [ "$1" = parse ]; then echo '[{"path":"main.tf","contents":{}}]'; else cat >/dev/null; exit "${POLICY_EXIT:-0}"; fi
`)
	for _, tool := range []string{"docker", "open", "xdg-open", "brew", "git", "rsync", "tflint", "checkov", "pre-commit", "tfenv", "opa"} {
		write(t, root+"/bin/"+tool, "#!/bin/bash\necho \""+tool+" $*\" >> \"$TRACE\"\n")
	}
}

type result struct {
	status        int
	calls, stdout string
}

var planpath = regexp.MustCompile(`(-out=|show -json |apply -compact-warnings )[^ \n]*\.?(tfplan|[[:alnum:]]{6})( |\n)`)

func invoke(t *testing.T, dir, exe string, args, extra []string) result {
	t.Helper()
	trace := dir + "/calls"
	write(t, trace, "")
	c := exec.Command(exe, args...)
	c.Dir = dir
	c.Env = append([]string{"PATH=" + dir + "/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin", "TRACE=" + trace, "HOME=" + dir, "TMPDIR=" + dir, "RUN_LOG=0", "TF_FEATURE_OPEN_PLAN_REVIEW=0", "TF_CONFTEST_AUTO=0"}, extra...)
	var out, diagnostic strings.Builder
	c.Stdout = &out
	c.Stderr = &diagnostic
	status := 0
	if err := c.Run(); err != nil {
		var e *exec.ExitError
		if !errors.As(err, &e) {
			t.Fatal(err)
		}
		status = e.ExitCode()
		t.Log(diagnostic.String())
	}
	data, _ := os.ReadFile(trace)
	log := strings.ReplaceAll(string(data), dir, "ROOT")
	log = planpath.ReplaceAllString(log, "${1}PLAN${3}")
	return result{status, log, out.String()}
}

func TestParity(t *testing.T) {
	src, err := filepath.Abs("../testdata")
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir() + "/tfgo"
	if b, err := exec.Command("go", "build", "-o", bin, "../cmd/tfgo").CombinedOutput(); err != nil {
		t.Fatal(string(b))
	}
	for _, portable := range []bool{false, true} {
		target, env := src+"/project", "uat"
		if portable {
			target, env = src+"/portable", "staging"
		}
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		fixture(t, target, dir)
		t.Run(fmt.Sprintf("guards/portable=%t", portable), func(t *testing.T) {
			for _, env := range []string{"TF_CLI_ARGS='-lock=false'", "TF_CLI_ARGS_apply=\"--auto-approve\"", "TF_CLI_ARGS_plan=-destroy"} {
				got := invoke(t, dir, bin, strings.Fields("b platform apply"), []string{env})
				if got.status == 0 || got.calls != "" {
					t.Fatalf("%s: %+v", env, got)
				}
			}
			got := invoke(t, dir, bin, strings.Fields("b platform plan"), []string{"INIT_EXIT=7"})
			if got.status == 0 || !strings.Contains(got.calls, " init ") || strings.Contains(got.calls, " plan ") {
				t.Fatalf("init failure: %+v", got)
			}
		})
		t.Run(fmt.Sprintf("plan-scope/portable=%t", portable), func(t *testing.T) {
			write(t, dir+"/one.tfplan", "fixture")
			injected := invoke(t, dir, bin, strings.Fields("b all plan"), []string{"TF_CLI_ARGS_plan=-out=shared"})
			if injected.status == 0 || injected.calls != "" {
				t.Fatal("shared plan output in environment reached terraform")
			}
			for _, line := range []string{"b demo,platform apply one.tfplan", "b all plan -out shared", "b all plan --save-plan=shared", "b all apply saved.bin"} {
				got := invoke(t, dir, bin, strings.Fields(line), nil)
				if got.status == 0 || got.calls != "" {
					t.Fatalf("%s should fail before init: %+v", line, got)
				}
			}
			got := invoke(t, dir, bin, strings.Fields("b all plan --save-plan"), nil)
			plans, _ := filepath.Glob(dir + "/tf/tmp/plans/*.tfplan")
			if got.status != 0 || len(plans) != 2 || strings.Count(got.calls, " plan ") != 2 {
				t.Fatalf("expected two distinct saved plans: %+v %v", got, plans)
			}
		})
		t.Run(fmt.Sprintf("defaults/portable=%t", portable), func(t *testing.T) {
			write(t, dir+"/one.tfplan", "fixture")
			got := invoke(t, dir, bin, []string{"i", "web", env, "plan"}, []string{"CHECK_DEFAULTS=1", "TF_CLI_ARGS_plan=-target=module.sample"})
			if got.status != 0 || !strings.Contains(got.calls, "defaults=-target=module.sample") || !strings.Contains(got.calls, "-var-file=") {
				t.Fatalf("plan defaults lost: %+v", got)
			}
			got = invoke(t, dir, bin, []string{"i", "web", env, "apply"}, []string{"TF_CLI_ARGS_apply=-target=module.sample", "PLAN_EXIT=0"})
			if got.status != 0 || !strings.Contains(got.calls, "-target=module.sample") || !strings.Contains(got.calls, "-var-file=") {
				t.Fatalf("apply scope lost: %+v", got)
			}
			for _, tc := range []struct{ args, extra []string }{
				{[]string{"-target=module.sample", "one.tfplan"}, nil},
				{[]string{"one.tfplan", "-replace=demo.item"}, nil},
				{[]string{"one.tfplan"}, []string{"TF_CLI_ARGS_apply=-target=module.sample"}},
				{nil, []string{"TF_CLI_ARGS_apply=one.tfplan"}},
			} {
				got := invoke(t, dir, bin, append([]string{"b", "demo", "apply"}, tc.args...), tc.extra)
				if got.status == 0 || got.calls != "" {
					t.Fatalf("invalid saved plan arguments reached terraform: %+v", got)
				}
			}
			for _, name := range []string{"", "sample"} {
				args := []string{"b", "demo", "-oj"}
				if name != "" {
					args = append(args, name)
				}
				got := invoke(t, dir, bin, args, nil)
				if got.status != 0 || !strings.HasSuffix(got.calls, strings.TrimSpace("output -json "+name)+"\n") || got.stdout != "{\"sample\":1}\n" {
					t.Fatalf("native JSON output: %+v", got)
				}
			}
		})
		if portable {
			t.Run("policy-skip", func(t *testing.T) {
				write(t, dir+"/base/demo/policies/check.rego", "package main")
				write(t, dir+"/bin/conftest", `#!/bin/sh
case " $* " in *" --no-fail "*) exit "${TOOL_ERROR:-0}";; *) exit 1;; esac
`)
				for _, tc := range []struct {
					skip, toolError string
					want            int
				}{{"0", "0", 1}, {"1", "0", 0}, {"1", "1", 1}, {"1", "2", 2}} {
					got := invoke(t, dir, bin, []string{"b", "demo", "plan"}, []string{"TF_CONFTEST_AUTO=1", "TF_CONFTEST_SKIP=" + tc.skip, "TOOL_ERROR=" + tc.toolError})
					if got.status != tc.want {
						t.Fatalf("%+v: %+v", tc, got)
					}
				}
			})
		}
		t.Run(fmt.Sprintf("batch-exit/portable=%t", portable), func(t *testing.T) {
			got := invoke(t, dir, bin, []string{"b", "all", "plan", "-detailed-exitcode"}, nil)
			if got.status != 2 || strings.Count(got.calls, " plan ") != 2 {
				t.Fatalf("status %d, calls %s", got.status, got.calls)
			}
		})
		t.Run(fmt.Sprintf("policy-only/portable=%t", portable), func(t *testing.T) {
			write(t, dir+"/bin/tflint", `#!/bin/sh
echo "$TFLINT_OPA_TEST $TFLINT_OPA_POLICY_DIR" >>"$TRACE"
exit "${LINT_EXIT:-0}"
`)
			write(t, dir+"/tf/.tflint.d/advisories/sample.rego", "")
			args := []string{"lint", "tf/.tflint.d/advisories/sample.rego"}
			got := invoke(t, dir, bin, args, nil)
			if got.status != 0 || strings.Count(got.calls, "1 ROOT/") != 2 || !strings.Contains(got.calls, "/policies\n") || !strings.Contains(got.calls, "/advisories\n") {
				t.Fatalf("status %d, calls %s", got.status, got.calls)
			}
			if invoke(t, dir, bin, args, []string{"LINT_EXIT=1"}).status == 0 {
				t.Fatal("ignored policy failure")
			}
		})
		write(t, dir+"/scripts/check/nested/check-probe.sh", "#!/bin/bash\nprintf '<%s>\\n' \"$@\"\n")
		t.Run(fmt.Sprintf("ops/portable=%t", portable), func(t *testing.T) {
			write(t, dir+"/scripts/check/health.py", "#!/usr/bin/env python3\nfrom common import status\nprint(status)\n")
			write(t, dir+"/scripts/check/common.py", "status = 'ready'\n")
			for _, tc := range []struct {
				args []string
				want string
			}{
				{[]string{"ops", "list"}, "probe"},
				{[]string{"ops", "check", "nested", "probe", "two words", ""}, "<two words>\n<>\n"},
				{[]string{"ops", "health"}, "ready\n"},
			} {
				got := invoke(t, dir, bin, tc.args, nil)
				if got.status != 0 || !strings.Contains(got.stdout, tc.want) {
					t.Fatalf("%v: %+v", tc.args, got)
				}
			}
			write(t, dir+"/scripts/check/fail.sh", "#!/bin/bash\nexit 17\n")
			got := invoke(t, dir, bin, []string{"ops", "check", "fail", "--hours", "6", "--token", "private-marker"}, []string{"RUN_LOG=1"})
			logs := invoke(t, dir, bin, []string{"ops", "logs", "fail"}, nil)
			if got.status != 17 || logs.status != 0 || !strings.Contains(logs.stdout, "EXIT 17") ||
				!strings.Contains(logs.stdout, "--hours 6 <redacted>") || strings.Contains(logs.stdout, "private-marker") {
				t.Fatalf("OPS failure or redaction: status=%d logs=%+v", got.status, logs)
			}
		})
		t.Run(fmt.Sprintf("menu/portable=%t", portable), func(t *testing.T) {
			if got := invoke(t, dir, bin, []string{"b", "-a"}, nil); got.status == 0 || got.calls != "" {
				t.Fatalf("noninteractive menu executed: %+v", got)
			}
			script, err := filepath.Abs("menu.py")
			if err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"cancel", "escape", "select", "custom", "custom-escape", "confirm-interrupt", "confirm-cancel", "confirm-skip", "target", "local", "apply-target", "ops"} {
				var extra []string
				if mode == "target" {
					extra = []string{"INIT_NOISE=1"}
				}
				if strings.HasPrefix(mode, "confirm-") {
					extra = []string{"RUN_LOG=1"}
				}
				got := invoke(t, dir, "python3", []string{script, bin, mode}, extra)
				if got.status != 0 {
					t.Fatalf("menu %s failed", mode)
				}
				if mode == "ops" {
					if got.stdout != "<two words>\n" || got.calls != "" {
						t.Fatalf("ops menu: %+v", got)
					}
					continue
				}
				if mode == "confirm-skip" {
					log := invoke(t, dir, bin, []string{"logs"}, nil)
					for _, outcome := range []string{"CANCELLED", "SKIPPED", "APPLIED"} {
						if !strings.Contains(log.stdout, outcome) {
							t.Fatalf("missing audit status %s: %s", outcome, log.stdout)
						}
					}
					if strings.Contains(got.calls, "auto-approve") || strings.Count(got.calls, " init ") != 2 || strings.Count(got.calls, " apply ") != 1 || !strings.Contains(got.calls, "/base/platform apply ") {
						t.Fatalf("expected only the second workspace: %s", got.calls)
					}
					continue
				}
				if mode == "confirm-interrupt" || mode == "confirm-cancel" {
					if strings.Count(got.calls, " init ") != 1 || !strings.Contains(got.calls, "-parallelism=4") || strings.Contains(got.calls, " apply ") {
						t.Fatalf("unexpected calls: %s", got.calls)
					}
					continue
				}
				if mode == "local" {
					if strings.Count(got.calls, " init ") != 1 || strings.Contains(got.calls, " state list") || !strings.Contains(got.calls, "-target=terraform_data.sample") {
						t.Fatalf("local target routing: %+v", got)
					}
					continue
				}
				if mode == "target" {
					if got.stdout != "" || !strings.Contains(got.calls, " state list terraform_data.sample\n") || strings.Contains(got.calls, " plan ") || strings.Contains(got.calls, " apply ") {
						t.Fatalf("invalid target cancellation: %+v", got)
					}
					continue
				}
				if mode != "select" && mode != "custom" {
					if got.calls != "" || got.stdout != "" {
						t.Fatalf("cancelled menu executed: %+v", got)
					}
					continue
				}
				args := []string{"b", "demo", "plan"}
				if mode == "custom" {
					args = append(args, "-refresh=false", "-parallelism=4")
				}
				direct := invoke(t, dir, bin, args, nil)
				if direct.status != 0 || !strings.Contains(direct.calls, "plan ") || got.calls != direct.calls || got.stdout != direct.stdout {
					t.Fatalf("menu %+v direct %+v", got, direct)
				}
			}
		})
		cases := []string{"b platform init", "b platform validate", "b platform fmt -check", "b platform output -json", "b platform state list", "b platform state show terraform_data.sample", "b platform plan -refresh=false", "b platform plan -detailed-exitcode", "b platform plan -destroy", "b platform plan -replace=terraform_data.sample", "b platform destroy", "b platform apply -destroy", "b platform apply -auto-approve", "b platform apply -lock=false", "b platform state rm terraform_data.sample", "b platform state mv a b", "b platform state push fake", "b platform state pull", "i web ENV plan", "i web ENV output -json", "i web ENV state list", "i web ENV validate", "i web ENV init", "i web ENV fmt", "i web ENV providers"}
		if !portable {
			cases = append(cases, "base plan", "b platform,demo fmt", "b all validate", "b all fmt --group demo", "i all fmt --group uat", "i web,job uat,prod fmt", "i web uat -oj sample", "i web uat plan -target=module.sample -replace=terraform_data.sample", "i web uat import terraform_data.sample fake", "i web uat refresh", "b demo console", "b demo providers", "b demo version", "b demo workspace list", "b demo graph", "b demo taint terraform_data.sample", "b demo untaint terraform_data.sample", "b demo force-unlock fake", "b platform plan --save-plan -detailed-exitcode")
		}
		for _, line := range cases {
			line = strings.ReplaceAll(line, "ENV", env)
			t.Run(fmt.Sprintf("portable=%v/%s", portable, line), func(t *testing.T) {
				args := strings.Fields(line)
				got := invoke(t, dir, bin, args, nil)
				want := 0
				switch {
				case line == "b platform plan -replace=terraform_data.sample", line == "b platform plan --save-plan -detailed-exitcode":
					want = 1
				case strings.Contains(line, "-detailed-exitcode"):
					want = 2
				case strings.HasPrefix(line, "b platform destroy"), strings.HasPrefix(line, "b platform apply"), strings.HasPrefix(line, "b platform state rm"), strings.HasPrefix(line, "b platform state mv"), strings.HasPrefix(line, "b platform state push"), strings.HasPrefix(line, "b platform state pull"):
					want = 1
				}
				if got.status != want || (want == 1) != (got.calls == "") {
					t.Fatalf("%s: expected status %d, got %+v", line, want, got)
				}
				if line == "i web uat -oj sample" && !strings.HasSuffix(got.calls, "output -json sample\n") {
					t.Fatalf("output selection: %+v", got)
				}
			})
		}
	}
}
