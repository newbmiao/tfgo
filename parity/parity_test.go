// CLI fixtures run in disposable checkouts. Every external infrastructure
// tool is a recording stub. No provider, backend or login is available here.
package parity

import (
	"errors"
	"fmt"
	"github.com/newbmiao/tfgo/internal/testutil"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	testutil.Write(t, path, body, 0700)
}
func fixture(t *testing.T, src, root string) {
	t.Helper()
	for _, mask := range []string{"tf/customize/config.yaml", "tf/customize/policies/*.rego"} {
		paths, _ := filepath.Glob(filepath.Join(src, mask))
		for _, p := range paths {
			name, _ := filepath.Rel(src, p)
			write(t, filepath.Join(root, name), testutil.Read(t, p))
		}
	}
	for _, name := range []string{"main.tf", "backend.hcl"} {
		write(t, root+"/base/demo/"+name, testutil.Read(t, "../testdata/base/demo/"+name))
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
if [ -n "$EXPECT_ENV" ]; then
  [[ "$TF_DATA_DIR" == "$PWD/infra/web/.terraform/$EXPECT_ENV" ]] || exit 97
  backend="$PWD/infra/web/config/$EXPECT_ENV/backend.hcl"
  case "$2" in
    init)
      [[ " $* " == *" -backend-config=$backend "* ]] || exit 98
      mkdir -p "$TF_DATA_DIR" && echo "$backend" > "$TF_DATA_DIR/backend" || exit 99 ;;
    plan)
      # Interleave a second TFGo process after init, before reading the backend.
      if [ "$EXPECT_ENV" != prod ]; then
        env -u TF_DATA_DIR EXPECT_ENV=prod "$TFGO_BIN" i web prod plan || exit 100
      fi
      [[ $(cat "$TF_DATA_DIR/backend") == "$backend" ]] || exit 101 ;;
  esac
fi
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
	write(t, root+"/scripts/check/nested/check-probe.sh", "#!/bin/bash\nprintf '<%s>\\n' \"$@\"\n")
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
	log := strings.ReplaceAll(testutil.Read(t, trace), dir, "ROOT")
	log = planpath.ReplaceAllString(log, "${1}PLAN${3}")
	return result{status, log, out.String()}
}

func TestParity(t *testing.T) {
	src, err := filepath.Abs("../testdata")
	testutil.Must(t, err)

	bin := os.Getenv("TFGO_PARITY_BIN")
	if bin == "" {
		bin = t.TempDir() + "/tfgo"
		if b, err := exec.Command("go", "build", "-o", bin, "../cmd/tfgo").CombinedOutput(); err != nil {
			t.Fatal(string(b))
		}
	}
	bin, err = filepath.Abs(bin)
	testutil.Must(t, err)
	for _, portable := range []bool{false, true} {
		target, env := src+"/project", "uat"
		if portable {
			target, env = src+"/portable", "staging"
		}
		dir, err := filepath.EvalSymlinks(t.TempDir())
		testutil.Must(t, err)
		fixture(t, target, dir)
		c := checkout{dir, bin, env, portable}
		suffix := fmt.Sprintf("/portable=%t", portable)
		t.Run("guards"+suffix, c.guards)
		t.Run("environment-data"+suffix, c.environmentData)
		t.Run("plan-retry"+suffix, c.planRetry)
		t.Run("plan-scope"+suffix, c.planScope)
		t.Run("defaults"+suffix, c.defaults)
		if portable {
			t.Run("policy-skip", c.policySkip)
		}
		t.Run("batch-exit"+suffix, c.batchExit)
		t.Run("policy-only"+suffix, c.policyOnly)
		t.Run("ops"+suffix, c.ops)
		t.Run("menu"+suffix, c.menu)
		c.commands(t)
	}
}

type checkout struct {
	dir, bin, env string
	portable      bool
}

func (c checkout) run(t *testing.T, args []string, extra ...string) result {
	t.Helper()
	return invoke(t, c.dir, c.bin, args, extra)
}

func (c checkout) guards(t *testing.T) {
	write(t, c.dir+"/one.tfplan", "fixture")
	for _, tc := range []struct{ cmd, env string }{
		{"b platform apply", "TF_CLI_ARGS='-lock=false'"},
		{"b platform apply", `TF_CLI_ARGS_apply="--auto-approve"`},
		{"b platform apply", "TF_CLI_ARGS_plan=-destroy"},
		{"b all plan", "TF_CLI_ARGS_plan=-out=shared"},
		{"b all apply", "TF_CLI_ARGS_apply=--save-plan=shared"},
		{"b demo,platform apply one.tfplan", ""},
		{"b all plan -out shared", ""},
		{"b all plan --save-plan=shared", ""},
		{"b all apply saved.bin", ""},
		{"b demo apply -target=module.sample one.tfplan", ""},
		{"b demo apply one.tfplan -replace=demo.item", ""},
		{"b demo apply one.tfplan", "TF_CLI_ARGS_apply=-target=module.sample"},
		{"b demo apply", "TF_CLI_ARGS_apply=one.tfplan"},
		{"b -a", ""},
	} {
		var extra []string
		if tc.env != "" {
			extra = []string{tc.env}
		}
		got := c.run(t, strings.Fields(tc.cmd), extra...)
		if got.status == 0 || got.calls != "" {
			t.Fatalf("%+v should fail before init: %+v", tc, got)
		}
	}
	got := c.run(t, strings.Fields("b platform plan"), "INIT_EXIT=7")
	if got.status == 0 || !strings.Contains(got.calls, " init ") || strings.Contains(got.calls, " plan ") {
		t.Fatalf("init failure: %+v", got)
	}
}

func (c checkout) environmentData(t *testing.T) {
	got := c.run(t, []string{"i", "web", c.env, "plan"}, "EXPECT_ENV="+c.env, "TFGO_BIN="+c.bin)
	if got.status != 0 || strings.Count(got.calls, " plan ") != 2 {
		t.Fatal(got)
	}
}

func (c checkout) planRetry(t *testing.T) {
	args := strings.Fields("b demo plan --save-plan=retry.tfplan")
	if got := c.run(t, args, "PLAN_EXIT=1"); got.status != 1 {
		t.Fatal(got)
	}
	if got := c.run(t, args); got.status != 0 {
		t.Fatal(got)
	}
}

func (c checkout) planScope(t *testing.T) {
	got := c.run(t, strings.Fields("b all plan --save-plan"))
	plans, _ := filepath.Glob(c.dir + "/tf/tmp/plans/*.tfplan")
	if got.status != 0 || len(plans) != 2 || strings.Count(got.calls, " plan ") != 2 {
		t.Fatalf("expected two distinct saved plans: %+v %v", got, plans)
	}
}

func (c checkout) defaults(t *testing.T) {
	got := c.run(t, []string{"i", "web", c.env, "plan"}, "CHECK_DEFAULTS=1", "TF_CLI_ARGS_plan=-target=module.sample")
	if got.status != 0 || !strings.Contains(got.calls, "defaults=-target=module.sample") || !strings.Contains(got.calls, "-var-file=") {
		t.Fatalf("plan defaults lost: %+v", got)
	}
	got = c.run(t, []string{"i", "web", c.env, "apply"}, "TF_CLI_ARGS_apply=-target=module.sample", "PLAN_EXIT=0")
	if got.status != 0 || !strings.Contains(got.calls, "-target=module.sample") || !strings.Contains(got.calls, "-var-file=") {
		t.Fatalf("apply scope lost: %+v", got)
	}
	for _, tc := range []struct{ args, call string }{
		{"output -json", "output -json"},
		{"-oj sample", "output -json sample"},
	} {
		got := c.run(t, strings.Fields("b demo "+tc.args))
		if got.status != 0 || !strings.HasSuffix(got.calls, tc.call+"\n") || got.stdout != "{\"sample\":1}\n" {
			t.Fatalf("native JSON output: %+v", got)
		}
	}
}

func (c checkout) policySkip(t *testing.T) {
	write(t, c.dir+"/base/demo/policies/check.rego", "package main")
	write(t, c.dir+"/bin/conftest", `#!/bin/sh
case " $* " in *" --no-fail "*) exit "${TOOL_ERROR:-0}";; *) exit 1;; esac
`)
	for _, tc := range []struct {
		skip, toolError string
		want            int
	}{{"0", "0", 1}, {"1", "0", 0}, {"1", "1", 1}, {"1", "2", 2}} {
		got := c.run(t, []string{"b", "demo", "plan"}, "TF_CONFTEST_AUTO=1", "TF_CONFTEST_SKIP="+tc.skip, "TOOL_ERROR="+tc.toolError)
		if got.status != tc.want {
			t.Fatalf("%+v: %+v", tc, got)
		}
	}
}

func (c checkout) batchExit(t *testing.T) {
	got := c.run(t, []string{"b", "all", "plan", "-detailed-exitcode"})
	if got.status != 2 || strings.Count(got.calls, " plan ") != 2 {
		t.Fatalf("status %d, calls %s", got.status, got.calls)
	}
}

func (c checkout) policyOnly(t *testing.T) {
	write(t, c.dir+"/bin/tflint", `#!/bin/sh
echo "$TFLINT_OPA_TEST $TFLINT_OPA_POLICY_DIR" >>"$TRACE"
exit "${LINT_EXIT:-0}"
`)
	write(t, c.dir+"/tf/.tflint.d/advisories/sample.rego", "")
	args := []string{"lint", "tf/.tflint.d/advisories/sample.rego"}
	got := c.run(t, args)
	if got.status != 0 || strings.Count(got.calls, "1 ROOT/") != 2 || !strings.Contains(got.calls, "/policies\n") || !strings.Contains(got.calls, "/advisories\n") {
		t.Fatalf("status %d, calls %s", got.status, got.calls)
	}
	if c.run(t, args, "LINT_EXIT=1").status == 0 {
		t.Fatal("ignored policy failure")
	}
}

func (c checkout) ops(t *testing.T) {
	write(t, c.dir+"/scripts/check/health.py", "#!/usr/bin/env python3\nfrom common import status\nprint(status)\n")
	write(t, c.dir+"/scripts/check/common.py", "status = 'ready'\n")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"ops", "list"}, "probe"},
		{[]string{"ops", "check", "nested", "probe", "two words", ""}, "<two words>\n<>\n"},
		{[]string{"ops", "health"}, "ready\n"},
	} {
		got := c.run(t, tc.args)
		if got.status != 0 || !strings.Contains(got.stdout, tc.want) {
			t.Fatalf("%v: %+v", tc.args, got)
		}
	}
	write(t, c.dir+"/scripts/check/fail.sh", "#!/bin/bash\nexit 17\n")
	got := c.run(t, []string{"ops", "check", "fail", "--hours", "6", "--token", "private-marker"}, "RUN_LOG=1")
	logs := c.run(t, []string{"ops", "logs", "fail"})
	if got.status != 17 || logs.status != 0 || !strings.Contains(logs.stdout, "EXIT 17") ||
		!strings.Contains(logs.stdout, "--hours 6 <redacted>") || strings.Contains(logs.stdout, "private-marker") {
		t.Fatalf("OPS failure or redaction: status=%d logs=%+v", got.status, logs)
	}
}

func (c checkout) menu(t *testing.T) {
	script, err := filepath.Abs("menu.py")
	testutil.Must(t, err)
	modes := []string{"select", "target", "ops"}
	if !c.portable {
		modes = append(modes, "cancel", "escape", "custom", "custom-escape", "confirm-interrupt", "confirm-cancel", "confirm-skip", "confirm-tamper", "local", "apply-target")
	}
	for _, mode := range modes {
		var extra []string
		if mode == "target" {
			extra = []string{"INIT_NOISE=1"}
		}
		if strings.HasPrefix(mode, "confirm-") {
			extra = []string{"RUN_LOG=1"}
		}
		got := invoke(t, c.dir, "python3", []string{script, c.bin, mode}, extra)
		if got.status != 0 {
			t.Fatalf("menu %s failed", mode)
		}
		c.checkMenu(t, mode, got)
	}
}

func (c checkout) checkMenu(t *testing.T, mode string, got result) {
	t.Helper()
	switch mode {
	case "ops":
		if got.stdout != "<two words>\n" || got.calls != "" {
			t.Fatalf("ops menu: %+v", got)
		}
	case "confirm-skip":
		log := c.run(t, []string{"logs"})
		for _, outcome := range []string{"CANCELLED", "SKIPPED", "APPLIED"} {
			if !strings.Contains(log.stdout, outcome) {
				t.Fatalf("missing audit status %s: %s", outcome, log.stdout)
			}
		}
		if strings.Contains(got.calls, "auto-approve") || strings.Count(got.calls, " init ") != 2 || strings.Count(got.calls, " apply ") != 1 || !strings.Contains(got.calls, "/base/platform apply ") {
			t.Fatalf("expected only the second workspace: %s", got.calls)
		}
	case "confirm-interrupt", "confirm-cancel", "confirm-tamper":
		if strings.Count(got.calls, " init ") != 1 || !strings.Contains(got.calls, "-parallelism=4") || strings.Contains(got.calls, " apply ") {
			t.Fatalf("unexpected calls: %s", got.calls)
		}
	case "local":
		if strings.Count(got.calls, " init ") != 1 || strings.Contains(got.calls, " state list") || !strings.Contains(got.calls, "-target=terraform_data.sample") {
			t.Fatalf("local target routing: %+v", got)
		}
	case "target":
		if got.stdout != "" || !strings.Contains(got.calls, " state list terraform_data.sample\n") || strings.Contains(got.calls, " plan ") || strings.Contains(got.calls, " apply ") {
			t.Fatalf("invalid target cancellation: %+v", got)
		}
	case "select", "custom":
		args := []string{"b", "demo", "plan"}
		if mode == "custom" {
			args = append(args, "-refresh=false", "-parallelism=4")
		}
		direct := c.run(t, args)
		if direct.status != 0 || !strings.Contains(direct.calls, "plan ") || got.calls != direct.calls || got.stdout != direct.stdout {
			t.Fatalf("menu %+v direct %+v", got, direct)
		}
	default:
		if got.calls != "" || got.stdout != "" {
			t.Fatalf("cancelled menu executed: %+v", got)
		}
	}
}

func (c checkout) commands(t *testing.T) {
	check := func(want int, commands ...string) {
		for _, line := range commands {
			line = strings.ReplaceAll(line, "ENV", c.env)
			t.Run(fmt.Sprintf("portable=%v/%s", c.portable, line), func(t *testing.T) {
				got := c.run(t, strings.Fields(line))
				if got.status != want || (want == 1) != (got.calls == "") {
					t.Fatalf("%s: expected status %d, got %+v", line, want, got)
				}

			})
		}
	}
	check(0, "b platform init", "b platform validate", "b platform fmt -check",
		"b platform state list", "b platform state show terraform_data.sample",
		"b platform plan -refresh=false", "b platform plan -destroy", "i web ENV output -json",
		"i web ENV state list", "i web ENV validate", "i web ENV init", "i web ENV fmt", "i web ENV providers")
	check(1, "b platform plan -replace=terraform_data.sample", "b platform destroy",
		"b platform apply -destroy", "b platform apply -auto-approve", "b platform apply -lock=false",
		"b platform state rm terraform_data.sample", "b platform state mv a b", "b platform state push fake", "b platform state pull")
	check(2, "b platform plan -detailed-exitcode")
	if !c.portable {
		check(0, "base plan", "b platform,demo fmt", "b all validate", "b all fmt --group demo",
			"i all fmt --group uat", "i web,job uat,prod fmt",
			"i web uat plan -target=module.sample -replace=terraform_data.sample", "i web uat import terraform_data.sample fake",
			"i web uat refresh", "b demo console", "b demo providers", "b demo version", "b demo workspace list",
			"b demo graph", "b demo taint terraform_data.sample", "b demo untaint terraform_data.sample", "b demo force-unlock fake")
		check(1, "b platform plan --save-plan -detailed-exitcode")
	}
}
