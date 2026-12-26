package workspace

import (
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/testutil"
)

func TestPreviewBeforeLaunch(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var diagnostic strings.Builder
	a := testutil.Open(t, t.TempDir())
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
	a := testutil.Open(t, "../../testdata")
	if r, err := Parse(a, []string{"b", "plan"}); err != nil || len(r.Units) != 1 || r.Units[0].Stack != "demo" {
		t.Fatalf("single stack: %+v %v", r, err)
	}
	names, err := localTargets(a, Unit{"base", "demo", ""}, false)
	if err != nil || !slices.Equal(names, []string{"terraform_data.sample"}) {
		t.Fatalf("local targets %v: %v", names, err)
	}
	r, err := Parse(a, strings.Fields("base all plan -refresh=false"))
	if err != nil || !r.Batch || len(r.Units) != 1 || r.Units[0].Config() != "base/demo" || r.Op != "plan" || !slices.Equal(r.Args, []string{"-refresh=false"}) {
		t.Fatalf("batch routing: %+v (%v)", r, err)
	}
	if _, err := Parse(a, []string{"b", "missing", "plan"}); err == nil {
		t.Fatal("unknown stack routed to demo")
	}
}

func TestBatchScope(t *testing.T) {
	root := t.TempDir()
	for _, stack := range []string{"web", "worker"} {
		dir := filepath.Join(root, "infra", stack)
		src := "module \"common\" {}\nresource \"terraform_data\" \"ignored\" {}\n"
		if stack == "web" {
			src += "module \"site\" {}\n"
		}
		testutil.Write(t, filepath.Join(dir, "main.tf"), src, 0600)
	}
	a := testutil.Open(t, root)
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
		testutil.Write(t, filepath.Join(dir, "main.tf"), "", 0600)
	}
	a := testutil.Open(t, root)
	r, err := Parse(a, strings.Fields("b all apply --group one one.tfplan"))
	if err != nil || len(r.Units) != 1 || r.Units[0].Stack != "one" {
		t.Fatalf("group: %+v %v", r, err)
	}
	testutil.Must(t, checkPlanScope(strings.Fields("-parallelism 2 --lock-timeout 30s -target module.example --save-plan")))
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
		{"-v", "validate", false, ""}, {"-o", "output", false, ""}, {"-o label", "output", false, "label"},
		{"-oj", "output", false, "-json"}, {"-oj label", "output", false, "-json label"},
	} {
		args := strings.Fields(tc.input)
		var r Request
		pick := tc.input == "-o" || tc.input == "-oj"
		err := r.parseMenu(a, args)
		if err != nil || !menuRequested(args) || !r.Menu || r.Op != tc.op ||
			r.Target != tc.target || r.PickOutput != pick || strings.Join(r.Args, " ") != tc.flags {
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

func TestSavedApplyOptions(t *testing.T) {
	flags := strings.Fields("-parallelism 4 -lock-timeout=30s -json -json=false -no-color")
	var opts planOptions
	testutil.Must(t, opts.parse(Request{Op: "apply", saved: "demo.tfplan", Args: flags}, "."))
	if opts.raw || strings.Join(opts.apply, " ") != "-parallelism 4 -lock-timeout=30s -no-color" {
		t.Fatal(opts)
	}
}

func TestReviewWorkspace(t *testing.T) {
	for _, tc := range []struct{ plan, want string }{
		{"infra.api-v2.uat.plan.20260101-120000.abc123456789.tfplan", "infra/api-v2/uat"},
		{"infra-api-v2-uat-20260101-120000.tfplan", "infra/api-v2/uat"},
		{"base.demo.apply.20260101-120000.abc123456789.tfplan", "base/demo"},
	} {
		got, err := reviewWorkspace(".", tc.plan, nil)
		if err != nil || strings.Join(got, "/") != tc.want {
			t.Fatal(tc.plan, got, err)
		}
	}
	if _, err := reviewWorkspace(".", "demo.tfplan", []string{"--workspace", "infra/all/prod"}); err == nil {
		t.Fatal("accepted batch workspace")
	}
}
