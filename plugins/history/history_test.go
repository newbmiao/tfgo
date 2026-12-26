package history

import (
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/testutil"
	"github.com/newbmiao/tfgo/plugins/planaudit"
	"github.com/newbmiao/tfgo/plugins/runlog"
)

func TestReviewLinkScope(t *testing.T) {
	a := testutil.Open(t, t.TempDir())
	testutil.Must(t, a.Prepare("plans"))
	const id = "abc123456789"
	name := "infra.demo.test.plan.20260101-120000." + id + ".review.html"
	testutil.Must(t, a.WriteFile(planaudit.Native+name, []byte("<meta name=\"review-id\" content=\""+id+"\">"), 0600))
	event := runlog.Event{Layer: "infra", Stack: "demo", Env: "test", Command: "plan", ReviewID: id}
	rows := []runlog.Row{{Event: event}, {Event: event}, {Event: event}}
	rows[1].Env = "prod"
	rows[2].Command = "apply"
	for _, live := range []bool{true, false} {
		var html strings.Builder
		testutil.Must(t, Render(&html, a, rows, live))
		prefix := "../plans/"
		if live {
			prefix = "review/"
		}
		if rows[0].Review != prefix+name || strings.Count(html.String(), "Open review") != 1 || rows[1].Review != "" || rows[2].Review != "" {
			t.Fatal("incorrect review association")
		}
	}
}
