package applyaudit

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/audit"
	"github.com/newbmiao/tfgo/internal/testutil"
	"github.com/newbmiao/tfgo/plugins/planaudit"
)

func TestInterleavedApply(t *testing.T) {
	plan, err := planaudit.Decode(strings.NewReader(`{"planned_values":{},"resource_changes":[
 {"address":"terraform_data.item[\"PRIVATE1\"]","change":{"actions":["create"]}},
 {"address":"terraform_data.item[\"PRIVATE2\"]","change":{"actions":["create"]}},
 {"address":"terraform_data.swap","change":{"actions":["delete","create"]}},
 {"address":"terraform_data.later","change":{"actions":["update"]}},
 {"address":"terraform_data.idle","change":{"actions":["no-op"]}}]}`))
	testutil.Must(t, err)
	input := `{"type":"apply_start","hook":{"resource":{"addr":"terraform_data.item[\"PRIVATE1\"]"},"action":"create"}}
{"type":"apply_start","hook":{"resource":{"addr":"terraform_data.item[\"PRIVATE2\"]"},"action":"create"}}
{"type":"apply_complete","hook":{"resource":{"addr":"terraform_data.item[\"PRIVATE2\"]"},"action":"create","id_value":"PRIVATE"}}
{"type":"apply_complete","hook":{"resource":{"addr":"terraform_data.swap"},"action":"delete"}}
{"type":"apply_errored","hook":{"resource":{"addr":"terraform_data.swap"},"action":"create"}}`
	var out strings.Builder
	s := New(&out, true)
	for i := 0; i < len(input); i += 7 {
		_, err := s.Write([]byte(input[i:min(i+7, len(input))]))
		testutil.Must(t, err)
	}
	rs := s.Finish(plan, 1)
	data, _ := json.Marshal(rs)
	if out.String() != input || strings.Contains(string(data), "PRIVATE") || rs.Summary() != "✓2 ✗1 ?1 ○1" || rs[0].Status != audit.Unknown || rs[1].Status != audit.Success || rs[2].Action != "delete" || rs[3].Status != audit.Failed || rs[4].Status != audit.NotStarted {
		t.Fatal(rs)
	}
}

func TestIncompleteStream(t *testing.T) {
	plan, err := planaudit.Decode(strings.NewReader(`{"planned_values":{},"resource_changes":[{"address":"terraform_data.demo","change":{"actions":["update"]}}]}`))
	testutil.Must(t, err)
	for _, tc := range []struct {
		line string
		exit int
	}{{"", 1}, {`{"type":"version"}`, 130}, {`{"type":"version"}`, 0}, {"{\"type\":\"version\"}\n{", 1}} {
		s := New(io.Discard, false)
		_, err := s.Write([]byte(tc.line))
		testutil.Must(t, err)
		if got := s.Finish(plan, tc.exit); len(got) != 1 || got[0].Status != audit.Unknown {
			t.Fatal(got)
		}
	}
}

func TestHumanOutput(t *testing.T) {
	var out strings.Builder
	s := New(&out, false)
	_, err := s.Write([]byte(`{"type":"outputs","@message":"Outputs: 2","outputs":{"key":{"sensitive":true,"value":"PRIVATE"},"other":{"sensitive":false,"value":42}}}
{"type":"apply_start","@message":"Updating resource","hook":{"resource":{"addr":"terraform_data.demo"},"action":"update"}}
{"type":"apply_complete","@message":"Update completed","hook":{"resource":{"addr":"terraform_data.demo"},"action":"update"}}
{"type":"log","@level":"warn","@message":"Warning: check update"}
{"type":"diagnostic","@message":"Error: denied","diagnostic":{"detail":"Check permissions."}}
{"type":"change_summary","@message":"Apply complete! Resources: 0 added, 1 changed, 0 destroyed."}
`))
	testutil.Must(t, err)
	want := "Warning: check update\nError: denied\nCheck permissions.\nApply complete! Resources: 0 added, 1 changed, 0 destroyed.\n"
	if out.String() != want {
		t.Fatalf("unexpected terminal output: %q", out.String())
	}
	if got := s.Finish(nil, 0); len(got) != 1 || got[0].Status != audit.Success {
		t.Fatalf("unexpected audit results: %v", got)
	}
}
