package runlog

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/planaudit"
)

func TestStructuredAndLegacyLogs(t *testing.T) {
	a, err := core.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.RunLog.Enabled = true
	a.PlanAudit.SaveJSON = true
	const id = "abc123456789"
	phase := int64(0)
	e := Event{RunID: "batch", Layer: "infra", Stack: "demo", Env: "test", Source: "agent", Command: "plan", Args: []string{"-var=PRIVATE", "-refresh=false"}, Outcome: "CHANGES", ExitCode: 2,
		DurationMS: Durations{Total: 1400, Terraform: 1300, Init: &phase}, Changes: &planaudit.Changes{Create: []string{`terraform_data.web["PRIVATE"]`}, Replace: []string{"terraform_data.swap"}}, PlanID: id}
	e.DurationMS.Record("plan", 1300*time.Millisecond)
	if err := Append(a, e); err != nil {
		t.Fatal(err)
	}
	path := Folder + a.Now.Format(time.DateOnly) + ".jsonl"
	data, err := a.ReadFile(path)
	if err != nil || strings.Contains(string(data), "PRIVATE") || strings.Contains(string(data), `"timing"`) {
		t.Fatal("unsafe or missing event", err)
	}
	var event Event
	if err := json.Unmarshal(data, &event); err != nil || event.Version != 3 || event.ExitCode != 2 || event.DurationMS.Init == nil || event.DurationMS.Apply != nil || event.Changes == nil || len(event.Changes.Replace) != 1 || event.Changes.Create[0] != "terraform_data.web[*]" {
		t.Fatal("incorrect v3 fields", err)
	}
	legacy := fmt.Sprintf(`{"version":1,"runId":"old","timestamp":%q,"layer":"i","stack":"demo","environment":"test","command":"apply","outcome":"NO_CHANGE","timing":"total=2000ms tf=1800ms","source":"tfgo"}`, a.Now.Add(-time.Second).Format(time.RFC3339))
	if err := a.WriteFile(path, append(data, legacy...), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := Read(a, 2, "", Filter{})
	if err != nil || len(rows) != 2 || rows[0].Total() != "2.00s" || rows[0].Workspace() != "infra/demo/test" {
		t.Fatal("mixed version read failed", err)
	}
	if strings.Contains(rows[0].Text(), "()") {
		t.Fatal(rows[0].Text())
	}
	brief := rows[1].Text()
	if !strings.Contains(brief, "1.40s (init=0.00s plan=1.30s)  +1 ±1  [agent]") || strings.Contains(brief, id) {
		t.Fatal(brief)
	}
	if full := rows[1].Verbose(); !strings.Contains(full, "init=0.00s plan=1.30s exit=2") || !strings.Contains(full, "planjson="+id) {
		t.Fatal(full)
	}
	if rows, err := Read(a, 2, "", Filter{Resource: "WEB"}); err != nil || len(rows) != 1 || !strings.Contains(rows[0].Verbose(), "±terraform_data.swap") {
		t.Fatal("missing persisted resource details")
	}
}

func TestLegacyCounts(t *testing.T) {
	a, err := core.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.Prepare("runs"); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf(`{"version":2,"runId":"run","timestamp":%q,"layer":"base","stack":"demo","command":"plan","outcome":"CHANGES","source":"cli","changes":{"create":3,"replace":1},"planId":"abc123456789"}`, a.Now.Format(time.RFC3339))
	if err := a.WriteFile(Folder+a.Now.Format(time.DateOnly)+".jsonl", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := Read(a, 1, "", Filter{})
	if err != nil || len(rows) != 1 || rows[0].Summary() != "+3 ±1" || rows[0].Changes != nil {
		t.Fatal(rows, err)
	}
}

func BenchmarkCompactLogs(b *testing.B) {
	a, err := core.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	if err := a.Prepare("runs"); err != nil {
		b.Fatal(err)
	}
	var data strings.Builder
	for i := range 20 {
		id := fmt.Sprintf("%012x", i)
		fmt.Fprintf(&data, `{"version":3,"runId":"run","timestamp":%q,"layer":"base","stack":"demo","command":"plan","outcome":"CHANGES","durationMs":{"total":1000,"terraform":1000},"exitCode":0,"source":"cli","changes":{"create":["terraform_data.demo"]},"planId":%q}`+"\n", a.Now.Format(time.RFC3339), id)
	}
	if err := a.WriteFile(Folder+a.Now.Format(time.DateOnly)+".jsonl", []byte(data.String()), 0600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		rows, err := Read(a, 1, "", Filter{})
		if err != nil || len(rows) != 20 {
			b.Fatal(err, len(rows))
		}
		for _, r := range rows {
			if !strings.Contains(r.Text(), "+1") {
				b.Fatal("missing summary")
			}
		}
	}
}
