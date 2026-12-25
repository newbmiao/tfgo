package main

import (
	"fmt"
	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/planaudit"
	"github.com/newbmiao/tfgo/plugins/runlog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	*testing.T
	root string
	now  time.Time
}

func setup(t *testing.T) fixture {
	t.Setenv("RUN_LOG", "1")
	t.Setenv("TF_FEATURE_PLAN_JSON", "1")
	return fixture{t, t.TempDir(), time.Now().UTC()}
}
func (f fixture) put(name, data string) {
	f.Helper()
	path := filepath.Join(f.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		f.Fatal(err)
	}
}
func (f fixture) read(name string) string {
	f.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, name))
	if err != nil {
		f.Fatal(err)
	}
	if strings.Contains(string(data), "SENSITIVE") {
		f.Fatal("private data leaked")
	}
	return string(data)
}
func (f fixture) call(input string, args ...string) string {
	f.Helper()
	var out strings.Builder
	if err := run(append([]string{"--root", f.root}, args...), strings.NewReader(input), &out); err != nil {
		f.Fatal(err)
	}
	if strings.Contains(out.String(), "SENSITIVE") {
		f.Fatal("private data leaked")
	}
	return out.String()
}
func (f fixture) fail(args ...string) {
	f.Helper()
	if run(append([]string{"--root", f.root}, args...), strings.NewReader(""), &strings.Builder{}) == nil {
		f.Fatal("expected failure", args)
	}
}

const plan = `{"planned_values":{},"resource_changes":[
 {"address":"module.site[\"SENSITIVE\"].terraform_data.web[0]","change":{"actions":["create"],"after":{"password":"SENSITIVE"}}},
 {"address":"terraform_data.ignore","change":{"actions":["no-op"]}},
 {"address":"terraform_data.swap","change":{"actions":["delete","create"]}},
 {"address":"terraform_data.v1","change":{"actions":["delete"]}},
 {"address":"terraform_data.v2","change":{"actions":["update"]}}]}`
const id = "abc123456789"
const page = "tf/tmp/dashboard/history.html"
const config = "tf/customize/config.yaml"

func TestHistory(t *testing.T) {
	f := setup(t)
	path := "tmp/executions/tf/" + f.now.Format(time.DateOnly) + ".log"
	line := f.now.Format(time.RFC3339) + "  MIXED  APPLIED: tf i alpha,beta test apply -refresh=false | CANCELLED: tf i demo prod apply planjson=" + id + " +1 +terraform_data.SENSITIVE  total=4472ms tf=3000ms (init=1.00s apply=2000ms)  [terminal, menu]\n"
	f.put(path, line)
	f.put(strings.Replace(path, "/tf/", "/ops/", 1), strings.ReplaceAll(line, "demo", "other"))
	got := f.call("", "logs", "-v")
	if !strings.Contains(got, "total=4.47s tf=3.00s (init=1.00s apply=2.00s)") || strings.Count(got, "APPLIED") != 2 || !strings.Contains(got, "CANCELLED") || strings.Contains(got, "other") || strings.Contains(got, "terraform_data") {
		t.Fatal(got)
	}
	f.put("tmp/terraform-plans/"+id+".plan.json", plan)
	if got = f.call("", "logs", "-v", id); strings.Contains(got, "terraform_data") {
		t.Fatal("legacy log unexpectedly read a plan file")
	}
	report := "tmp/terraform-plans/infra.demo.prod.apply.20260102-000000." + id + ".review.html"
	f.put(report, `<meta name="review-id" content="aaaaaaaaaaaa">`)
	f.call("", "logs", "--web")
	if strings.Contains(f.read(page), "Open review") {
		t.Fatal("mismatched review")
	}
	f.put(report, `<meta name="review-id" content="abc123456789">`)
	f.call("", "logs", "--web")
	if !strings.Contains(f.read(page), "../../../"+report) {
		t.Fatal("missing link")
	}
	b, _ := os.ReadFile(filepath.Join(f.root, path))
	if string(b) != line {
		t.Fatal("modified source log")
	}
}
func TestNativeRecord(t *testing.T) {
	f := setup(t)
	name := func(days int) string {
		return "tf/tmp/runs/" + f.now.AddDate(0, 0, -days).Format(time.DateOnly) + ".jsonl"
	}
	f.put(name(7), "")
	f.put(name(6), "")
	doc, err := planaudit.Decode(strings.NewReader(plan))
	if err != nil {
		t.Fatal(err)
	}
	changes, _, err := doc.Analyze()
	if err != nil {
		t.Fatal(err)
	}
	appendRun := func() {
		t.Helper()
		a, err := core.Open(f.root)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		err = runlog.Append(a, runlog.Event{RunID: "test", Source: "cli", Layer: "base", Stack: "demo", Command: "plan", Args: []string{"-var=SENSITIVE", "-refresh=false"}, Outcome: "CHANGES", DurationMS: runlog.Durations{Total: 900, Terraform: 750}, PlanID: id, Changes: &changes})
		if err != nil {
			t.Fatal(err)
		}
	}
	appendRun()
	if _, err := os.Stat(filepath.Join(f.root, name(7))); !os.IsNotExist(err) {
		t.Fatal("rotation")
	}
	f.read(name(6))
	if !strings.Contains(f.read(name(0)), "redacted") {
		t.Fatal("missing masked flag")
	}
	if v := f.call("", "logs", "-v"); !strings.Contains(v, "total=0.90s tf=0.75s") || !strings.Contains(v, "+module.site") {
		t.Fatal(v)
	}
	got := f.call("", "logs", "-v", "DEMO", "-d", "1", "--resource", "WEB")
	if !strings.Contains(got, "+1 ~1 -1 ±1 +module.site[*].terraform_data.web[0]") || strings.Contains(got, "APPLIED") {
		t.Fatal(got)
	}
	if got = f.call("", "logs", "-v", id); strings.Contains(got, "ignore") || !strings.Contains(got, "±terraform_data.swap") {
		t.Fatal(got)
	}
	if got = f.call("", "logs", "SWAP"); !strings.Contains(got, "+1 ~1 -1 ±1") || strings.Contains(got, "terraform_data") {
		t.Fatal(got)
	}
	t.Setenv("RUN_LOG", "0")
	appendRun()
	if strings.Count(f.call("", "logs"), "CHANGES") != 1 {
		t.Fatal("opt out ignored")
	}
}
func TestCustomView(t *testing.T) {
	f := setup(t)
	f.put(config, "schemaVersion: 1\nrunLog: {retentionDays: 2}\nextensions: [daily]")
	f.put("tf/customize/go/daily/view.yaml", "apiVersion: 1\ndays: 2\nfilter: {stack: demo}")
	for n, stack := range []string{"beta", "demo", "expired"} {
		day := f.now.AddDate(0, 0, -n)
		f.put("tmp/executions/tf/"+day.Format(time.DateOnly)+".log", fmt.Sprintf("%s  OK  tf b %s plan  total=1s  [terminal]\n", day.Format(time.RFC3339), stack))
	}
	if v := f.call("", "daily"); !strings.Contains(v, "demo") || strings.Contains(v, "beta") {
		t.Fatal(v)
	}
	f.fail("logs", "-d", "3")
	f.fail("audit", id)
	f.fail("record")
	f.fail("apply")
	for _, bad := range []string{`{"runLog":{"invalid":true}}`, `{"schemaVersion":2}`, `{"extensions":["daily","daily"]}`, `{"extensions":["logs"]}`, `{"extensions":["../x"]}`} {
		f.put(config, bad)
		f.fail("logs")
	}
}

func TestConfigCheck(t *testing.T) {
	f := setup(t)
	f.call("", "config-check")
	const version = "schemaVersion: 1\n"
	f.put(config, version+"plugins: {demo: {commands: [daily]}, inactive: {enabled: false, commands: [hidden]}}")
	help := f.call("", "help")
	if !strings.Contains(help, "daily") || strings.Contains(help, "hidden") {
		t.Fatal(help)
	}
	for _, bad := range []string{
		"schemaVersion: 1", "runLog: null", "runLog: {enabled: 'true'}", "runLog: {retentionDays: 0}", "runLog: {unknown: 1}",
		"ui: {theme: invalid}", "ui: {accent: invalid}",
		"workspace: {targetSource: unknown}",
		"entry: tf.sh",
		"workspace: {interactiveDefault: destroy}", "workspace: {environmentOrder: [qa, qa]}",
		"plugins: {demo: {commands: [config-check]}}", "plugins: {tfgo: {commands: [demo]}}",
		"plugins: {one: {commands: [abc]}, two: {commands: [abc]}}", "---\nschemaVersion: 1",
	} {
		f.put(config, version+bad)
		f.fail("config-check")
	}
	f.put(config, version+"extensions: [daily]")
	f.put("tf/customize/go/daily/view.yaml", "apiVersion: 1\nfilter: {typo: demo}")
	f.fail("config-check")
	f.fail("daily")
	f.call("", "logs")
	f.call("", "help")
	f.put(config, version+"extensions: [daily]\nplugins: {demo: {commands: [daily]}}")
	f.fail("help")
}

func TestDashboardReportScope(t *testing.T) {
	f := setup(t)
	stamp := f.now.Format(time.RFC3339)
	f.put(runlog.Folder+f.now.Format(time.DateOnly)+".jsonl", fmt.Sprintf(`{"version":3,"runId":"run","timestamp":%q,"layer":"base","stack":"demo","command":"plan","source":"cli","outcome":"CHANGES","planId":%q,"changes":{"create":["terraform_data.web"]}}`, stamp, id))
	const dir = "tf/tmp/plans/"
	const dashboard = "tf/tmp/dashboard/index.html"

	for _, item := range []struct{ stack, key string }{{"demo", id}, {"other", "bbbbbbbbbbbb"}, {"old", "cccccccccccc"}} {
		name := dir + "base." + item.stack + ".plan.20260101-010203." + item.key + ".review.html"
		f.put(name, `<meta name="review-id" content="`+item.key+`">`)
		if item.stack == "old" {
			old := f.now.AddDate(0, 0, -2)
			if err := os.Chtimes(filepath.Join(f.root, name), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, test := range []struct {
		args        []string
		demo, other bool
	}{
		{nil, true, true}, {[]string{"--stack", "demo"}, true, false}, {[]string{"--resource", "absent"}, false, false},
		{[]string{"--resource", "web"}, true, false}, {[]string{"--env", "absent"}, false, false},
	} {
		f.call("", append([]string{"dashboard", "--offline", "-d", "1"}, test.args...)...)
		html := f.read(dashboard)
		if strings.Contains(html, "base.demo.plan.") != test.demo || strings.Contains(html, "base.other.plan.") != test.other || strings.Contains(html, "base.old.plan.") {
			t.Fatalf("incorrect report scope %v", test.args)
		}
	}
}

func TestRedirectedOutput(t *testing.T) {
	f := setup(t)
	f.put("tf/keep", "")
	if err := os.Symlink("..", filepath.Join(f.root, "tf/tmp")); err != nil {
		t.Skip("symlinks unavailable")
	}
	f.fail("dashboard", "--offline")
}

func TestIndependentDashboard(t *testing.T) {
	f := setup(t)
	got := strings.TrimSpace(f.call("", "dashboard", "--offline"))
	if got != filepath.Join(f.root, "tf/tmp/dashboard/index.html") {
		t.Fatal(got)
	}
	html := f.read("tf/tmp/dashboard/index.html")
	if !strings.Contains(html, "tfgo · Explorer") || strings.Contains(html, "DATA_HERE") {
		t.Fatal("missing embedded dashboard")
	}
}

func TestGlobalHelpOutsideProject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())
	for _, flag := range []string{"help", "-h", "--help"} {
		var out strings.Builder
		if err := run([]string{flag}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "tfgo") {
			t.Fatalf("%s: %v, %q", flag, err, out.String())
		}
	}
	if err := run([]string{"config-check"}, strings.NewReader(""), &strings.Builder{}); err == nil {
		t.Fatal("project command accepted without a checkout")
	}
}

func TestDashboardRecovery(t *testing.T) {
	f := setup(t)
	f.put("base/demo/main.tf", "")
	f.put("base/demo/backend.hcl", `path = "terraform.tfstate"`)
	const config = "tf/customize/dashboard.yaml"
	const state = "base/demo/terraform.tfstate"
	f.put(config, `outputs:
  scalars: [sample]`)
	f.put(state, `{"version":4,"outputs":{"sample":{"value":"demo-first","type":"string"},"extra":{"sensitive":true,"value":"SENSITIVE"}}}`)
	check := func(stale, visible bool) {
		t.Helper()
		f.call("", "dashboard", "--offline")
		html := f.read("tf/tmp/dashboard/index.html")
		if strings.Contains(html, `"stale":true`) != stale || strings.Contains(html, "demo-first") != visible {
			t.Fatal("unexpected last snapshot or projection")
		}
	}
	check(false, true)
	f.put(state, "{")
	check(true, true)
	f.put(config, "{}")
	check(false, false)
	f.put(state, `{"version":4,"outputs":{}}`)
	check(false, false)
}
