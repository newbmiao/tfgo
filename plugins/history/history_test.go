package history

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/planaudit"
	"github.com/newbmiao/tfgo/plugins/runlog"
)

func BenchmarkFilteredHistory(b *testing.B) {
	a, err := core.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	if err := a.Prepare("plans"); err != nil {
		b.Fatal(err)
	}
	for i := range 500 {
		id := fmt.Sprintf("%012x", i)
		file := planaudit.Native + "base.demo.plan.20260101-120000." + id + ".review.html"
		if err := a.WriteFile(file, []byte(`<meta name="review-id" content="`+id+`">`), 0600); err != nil {
			b.Fatal(err)
		}
	}
	rows := []runlog.Row{{Event: runlog.Event{PlanID: "000000000001", Stack: "demo", Layer: "base", Timestamp: a.Now}}}
	b.ReportAllocs()
	for b.Loop() {
		if err := Render(io.Discard, a, rows, true); err != nil {
			b.Fatal(err)
		}
	}
}

func TestReviewLinkScope(t *testing.T) {
	a, err := core.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.Prepare("plans"); err != nil {
		t.Fatal(err)
	}
	const id = "abc123456789"
	name := "infra.demo.test.plan.20260101-120000." + id + ".review.html"
	if err := a.WriteFile(planaudit.Native+name, []byte("<meta name=\"review-id\" content=\""+id+"\">"), 0600); err != nil {
		t.Fatal(err)
	}
	event := runlog.Event{Layer: "infra", Stack: "demo", Env: "test", Command: "plan", ReviewID: id}
	rows := []runlog.Row{{Event: event}, {Event: event}, {Event: event}}
	rows[1].Env = "prod"
	rows[2].Command = "apply"
	for _, live := range []bool{true, false} {
		var html strings.Builder
		if err := Render(&html, a, rows, live); err != nil {
			t.Fatal(err)
		}
		prefix := "../plans/"
		if live {
			prefix = "review/"
		}
		if rows[0].Review != prefix+name || strings.Count(html.String(), "Open review") != 1 || rows[1].Review != "" || rows[2].Review != "" {
			t.Fatal("incorrect review association")
		}
	}
}
