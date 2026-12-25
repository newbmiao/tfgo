package workspace

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/core"
)

func TestPreviewBeforeLaunch(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var diagnostic strings.Builder
	a, err := core.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	x := execution{app: a, u: Unit{"infra", "demo", "test"}, errOut: &diagnostic}
	args := []string{"plan", "-refresh=false", "-var", "token=PRIVATE", "-target=module.app[\"PRIVATE\"]", "-out=/PRIVATE"}
	before := slices.Clone(args)
	if err := x.tf(io.Discard, args...); err == nil {
		t.Fatal("expected unavailable executable")
	}
	if !slices.Equal(args, before) {
		t.Fatal("preview changed execution arguments")
	}
	line := diagnostic.String()
	if !strings.HasPrefix(line, "> [infra.demo.test] terraform plan -refresh=false") || strings.Contains(line, "PRIVATE") || !strings.Contains(line, "-target=module.app[*]") {
		t.Fatal(line)
	}
	diagnostic.Reset()
	plan := filepath.Join(a.Name(), "tmp", "demo.tfplan")
	_ = x.tf(io.Discard, "init", "-backend-config="+filepath.Join(a.Name(), "base", "demo", "backend.hcl"), "-backend-config=access_key=PRIVATE")
	_ = x.tf(io.Discard, "plan", "-out="+plan)
	_ = x.tf(io.Discard, "show", "-json", plan)
	line = diagnostic.String()
	if strings.Contains(line, "PRIVATE") || !strings.Contains(line, "-backend-config=base/demo/backend.hcl") || !strings.Contains(line, "-out=tmp/demo.tfplan") || !strings.Contains(line, "show -json tmp/demo.tfplan") {
		t.Fatal(line)
	}
}

func TestLocalWorkspace(t *testing.T) {
	a, err := core.Open("../../testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if r, err := Parse(a, []string{"b", "plan"}); err != nil || len(r.Units) != 1 || r.Units[0].Stack != "demo" {
		t.Fatalf("single stack: %+v %v", r, err)
	}
	names, err := localTargets(a, Unit{"base", "demo", ""}, false)
	if err != nil || !slices.Equal(names, []string{"terraform_data.sample"}) {
		t.Fatalf("local targets %v: %v", names, err)
	}
	for _, line := range []string{"b demo plan -refresh=false", "base all plan -refresh=false", "b demo validate", "b demo fmt -check", "b demo state list", "b demo output -json"} {
		args := strings.Fields(line)
		r, err := Parse(a, args)
		if err != nil || len(r.Units) != 1 || r.Units[0].Config() != "base/demo" || r.Op != args[2] || !slices.Equal(r.Args, args[3:]) {
			t.Errorf("%s: %+v (%v)", line, r, err)
		}
	}
	if _, err := Parse(a, []string{"b", "missing", "plan"}); err == nil {
		t.Fatal("unknown stack routed to demo")
	}
}

func TestBatchScope(t *testing.T) {
	root := t.TempDir()
	for _, stack := range []string{"web", "worker"} {
		dir := filepath.Join(root, "infra", stack)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		src := "module \"common\" {}\nresource \"terraform_data\" \"ignored\" {}\n"
		if stack == "web" {
			src += "module \"site\" {}\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := core.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	selected := []Unit{{"infra", "web", "test"}, {"infra", "web", "prod"}, {"infra", "worker", "test"}}
	names, scope, err := batchTargets(a, selected)
	if err != nil || !slices.Equal(names, []string{"module.common", "module.site"}) || !slices.Equal(scope["module.site"], selected[:2]) || !slices.Equal(scope["module.common"], selected) {
		t.Fatalf("incorrect batch scope: %v %v %v", names, scope, err)
	}
}

func TestFlagsTitlePreservesScope(t *testing.T) {
	r := Request{Op: "apply", Units: []Unit{{"infra", "web", "uat"}, {"infra", "web", "prod"}, {"infra", "job", "uat"}}}
	if got := r.flagsTitle(); got != "apply flags · 3 workspaces · web:uat,prod  job:uat" {
		t.Fatal(got)
	}
	r.Units = r.Units[:1]
	if got := r.flagsTitle(); got != "infra.web.uat · apply flags" {
		t.Fatal(got)
	}
}

func TestCustomFlags(t *testing.T) {
	args, err := customFlags(`-parallelism=4 -target='example.item["a b"]'`)
	if err != nil || !slices.Equal(args, []string{"-parallelism=4", `-target=example.item["a b"]`}) {
		t.Fatal(args, err)
	}
	for _, line := range []string{"", "saved.tfplan", "--", "-target='broken", "-refresh=false ; echo"} {
		if _, err := customFlags(line); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
}

func TestPlanScopeAfterGrouping(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(root, "base", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := core.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	t.Setenv("PATH", t.TempDir())
	for _, line := range []string{"b all plan -out shared", "b one,two apply one.tfplan", "b all apply saved.bin", "b all plan --save-plan=out"} {
		var preview strings.Builder
		err := Run(a, strings.Fields(line), nil, io.Discard, &preview)
		if err != errPlanScope || preview.Len() != 0 {
			t.Fatalf("expected preflight failure for %q, got %v, %s", line, err, preview.String())
		}
	}
	r, err := Parse(a, strings.Fields("b all apply --group one one.tfplan"))
	if err != nil || len(r.Units) != 1 || r.Units[0].Stack != "one" {
		t.Fatalf("group: %+v %v", r, err)
	}
	if err := checkPlanScope(strings.Fields("-parallelism 2 -target module.example --save-plan")); err != nil {
		t.Fatal(err)
	}
}

func TestMenuShortcuts(t *testing.T) {
	a := new(core.App)
	a.Workspace.InteractiveDefault = "apply"
	t.Setenv("TF_FEATURE_INTERACTIVE_DEFAULT", "")
	for _, tc := range []struct {
		input, op string
		target    bool
		flags     string
	}{
		{"", "apply", false, ""}, {"-t", "apply", true, ""},
		{"-p", "plan", false, ""}, {"-a", "apply", false, ""},
		{"-pt", "plan", true, ""}, {"-p -t", "plan", true, ""},
		{"-at", "apply", true, ""}, {"-a -t", "apply", true, ""},
		{"-v", "validate", false, ""}, {"-o label", "output", false, "label"},
		{"-oj", "output", false, "-json"}, {"-oj label", "output", false, "-json label"},
	} {
		args := strings.Fields(tc.input)
		var r Request
		if err := r.parseMenu(a, args); err != nil || !menuRequested(args) || !r.Menu || r.Op != tc.op || r.Target != tc.target || strings.Join(r.Args, " ") != tc.flags {
			t.Errorf("%q: %+v (%v)", tc.input, r, err)
		}
	}
	for _, flag := range []string{"-i", "-ia", "-ip", "-it", "-iv", "-io", "-ioj", "-input=false", "-out", "-target"} {
		if menuRequested([]string{flag}) {
			t.Errorf("unexpected shortcut %s", flag)
		}
	}
	for _, s := range []string{"-p -a", "-pt -a", "-v -t", "-o -t", "-a -p", "-t -t"} {
		var r Request
		if r.parseMenu(a, strings.Fields(s)) == nil {
			t.Errorf("accepted %s", s)
		}
	}
	t.Setenv("TF_FEATURE_INTERACTIVE_DEFAULT", "plan")
	var r Request
	if err := r.parseMenu(a, []string{"-t"}); err != nil || r.Op != "plan" || !r.Target {
		t.Fatalf("default target: %+v %v", r, err)
	}
}
