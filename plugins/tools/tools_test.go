package tools

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/core"
)

// Only fixture executables are reachable, including on machines with real providers.
func fixture(t *testing.T) (tools, func(string, string), func() string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixtures")
	}
	root := t.TempDir()
	put := func(name, data string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put("tf/customize/.tflint.hcl", "")
	for _, kind := range []string{"policies", "advisories"} {
		put("tf/customize/.tflint.d/"+kind+"/rule.rego", "")
	}
	put(".terraform-version", "1.9.0\n")
	put(".pre-commit-config.yaml", "")
	t.Setenv("HOME", root)
	t.Setenv("TRACE", filepath.Join(root, "trace"))
	t.Setenv("PATH", filepath.Join(root, "bin"))
	t.Setenv("TF_DATA_DIR", "")
	t.Setenv("TFLINT_OPA_TEST", "")
	for _, name := range []string{"brew", "tfenv", "pre-commit", "terraform", "tflint", "conftest", "jq", "rg", "terraform-docs", "go", "fzf", "checkov"} {
		put("bin/"+name, `#!/bin/sh
echo "${PWD##*/} ${0##*/} $* ${TFLINT_OPA_POLICY_DIR##*/} ${TFLINT_OPA_TEST:-0}" >> "$TRACE"
case "${0##*/}:$1" in
 terraform:init) [ "${PWD##*/}" != broken ] || exit 7 ;;
 terraform:validate) [ "${PWD##*/}" != invalid ] || exit 8 ;;
 brew:install) for tool in "$@"; do /bin/ln -s "$0" "$PATH/${tool##*/}"; done ;;
esac
`)
	}
	a, err := core.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	a.Workspace.Profile = "project"
	a.Workspace.EnvironmentOrder = []string{"test", "prod"}
	a.Workspace.LintTestStack = "demo"
	return tools{a, io.Discard, root}, put, func() string {
		b, err := os.ReadFile(filepath.Join(root, "trace"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func TestLintProject(t *testing.T) {
	x, put, trace := fixture(t)
	x.Advisories.Plugins = []string{"demo"}
	x.Advisories.Rules = []string{"demo_rule"}
	x.Advisories.ModuleRules = []string{"terraform_documented_outputs"}
	for _, env := range []string{"test", "prod"} {
		put("infra/team/config/"+env+"/terraform.auto.tfvars", "")
	}
	put("infra/team/config/test/unrelated.auto.tfvars", "")
	for _, dir := range []string{"base/modules/shared", "infra/broken", "infra/invalid", "infra/team/modules/other"} {
		put(dir+"/main.tf", "")
	}
	err := x.lint([]string{"infra/team/main.tf", "infra/team/config/test/terraform.auto.tfvars", "base/modules/shared/main.tf", "infra/broken/main.tf", "infra/invalid/main.tf", "infra/team/modules/other/main.tf"})
	log := trace()
	if err == nil || strings.Count(log, "team terraform init") != 1 ||
		strings.Count(log, "team terraform validate") != 2 || strings.Count(log, "team tflint") != 4 ||
		strings.Count(log, "--chdir=") != 2 || strings.Contains(log, "unrelated") ||
		strings.Contains(log, "shared terraform validate") || !strings.Contains(log, "other terraform validate") ||
		strings.Contains(log, "broken tflint") || strings.Contains(log, "invalid tflint") ||
		!strings.Contains(log, "--enable-plugin=demo") || !strings.Contains(log, "--only=demo_rule") || strings.Count(log, "--only=terraform_documented_outputs") != 1 ||
		!strings.Contains(log, "base/demo policies 1") || !strings.Contains(log, "base/demo advisories 1") {
		t.Fatalf("lint error %v, calls:\n%s", err, log)
	}
}

func TestInstallProject(t *testing.T) {
	x, _, trace := fixture(t)
	for _, name := range []string{"checkov", "fzf", "go", "tflint"} {
		if err := os.Remove(filepath.Join(x.dir, "bin", name)); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := x.install(nil); err != nil {
			t.Fatal(err)
		}
	}
	log := trace()
	if strings.Contains(log, "tfenv use") {
		t.Fatal("changed global version")
	}
	for _, want := range []string{"terraform-linters/tap/tflint", "checkov", "fzf", " go", "tfenv install 1.9.0", "tflint --init"} {
		if !strings.Contains(log, want) {
			t.Fatalf("missing %s: %s", want, log)
		}
	}
	link, err := os.Readlink(filepath.Join(x.dir, ".tflint.d/policies"))
	if err != nil || link != filepath.Join(x.dir, "tf/customize/.tflint.d/policies") || strings.Count(log, "brew install") != 1 {
		t.Fatalf("link %q %v: %s", link, err, log)
	}
}

func TestInstallModes(t *testing.T) {
	x, _, trace := fixture(t)
	if err := x.install([]string{"other"}); err == nil {
		t.Fatal("unknown mode")
	}
	for _, mode := range []string{"hooks", "conftest"} {
		if err := x.install([]string{mode}); err != nil {
			t.Fatal(err)
		}
	}
	log := trace()
	if strings.Contains(log, "tfenv") || strings.Contains(log, "brew") || !strings.Contains(log, "pre-commit install --hook-type pre-commit --hook-type pre-push --hook-type commit-msg") || !strings.Contains(log, "pre-commit install-hooks") {
		t.Fatal(log)
	}
}

func TestSharedDataDir(t *testing.T) {
	x, put, trace := fixture(t)
	t.Setenv("TF_DATA_DIR", filepath.Join(x.dir, "data"))
	put("base/first/main.tf", "")
	put("base/second/main.tf", "")
	if err := x.lint([]string{"base/second/main.tf", "base/first/main.tf"}); err != nil {
		t.Fatal(err)
	}
	log := trace()
	end := strings.LastIndex(log, "first tflint")
	if end < 0 || strings.Index(log, "second terraform init") < end {
		t.Fatal(log)
	}
}

func TestInstallFailure(t *testing.T) {
	x, put, trace := fixture(t)
	if err := os.Remove(filepath.Join(x.dir, "bin/conftest")); err != nil {
		t.Fatal(err)
	}
	put("bin/brew", "#!/bin/sh\necho brew >> \"$TRACE\"\n")
	if err := x.install(nil); err == nil || !strings.Contains(err.Error(), "conftest") || trace() != "brew\n" {
		t.Fatalf("expected missing executable: %v", err)
	}
}

func TestInstallProtectsUserPolicies(t *testing.T) {
	x, put, trace := fixture(t)
	put(".tflint.d/policies/local.rego", "local")
	if err := x.install(nil); err == nil || strings.Contains(trace(), "tflint --init") {
		t.Fatal("continued after policy collision")
	}
	if b, err := x.ReadFile(".tflint.d/policies/local.rego"); err != nil || string(b) != "local" {
		t.Fatal("lost local policies")
	}
}

func TestPortableInstall(t *testing.T) {
	x, _, trace := fixture(t)
	x.Workspace.Profile = "portable"
	for _, name := range []string{"go", "checkov", "fzf"} {
		if err := os.Remove(filepath.Join(x.dir, "bin", name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.install(nil); err != nil || strings.Contains(trace(), "brew") {
		t.Fatalf("unexpected project tools: %v", err)
	}
}

func TestTemplateLint(t *testing.T) {
	x, put, trace := fixture(t)
	x.Workspace.Profile = "portable"
	if err := os.RemoveAll(filepath.Join(x.dir, "tf/customize")); err != nil {
		t.Fatal(err)
	}
	put("tf/.tflint.hcl", "")
	put("tf/.tflint.d/policies/example.rego", "")
	put("infra/app/config/staging/environment.auto.tfvars", "")
	put("infra/app/config/staging/workloads.auto.tfvars", "")
	put("infra/app/config/prod/environment.auto.tfvars", "")
	if err := x.lint([]string{"infra/app/config/staging/environment.auto.tfvars", "infra/app/main.tf"}); err != nil {
		t.Fatal(err)
	}
	log := trace()
	if strings.Count(log, "app terraform init") != 1 || strings.Count(log, "app tflint") != 2 || strings.Contains(log, "validate") || !strings.Contains(log, "--var-file=config/staging/environment.auto.tfvars --var-file=config/staging/workloads.auto.tfvars") || !strings.Contains(log, "--var-file=config/prod/environment.auto.tfvars") || !strings.Contains(log, "base/demo policies 1") {
		t.Fatal(log)
	}
}
