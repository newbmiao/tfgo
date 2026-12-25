package applyaudit

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/plugins/planaudit"
)

func TestInterleavedApply(t *testing.T) {
	plan, err := planaudit.Decode(strings.NewReader(`{"planned_values":{},"resource_changes":[
 {"address":"terraform_data.item[\"PRIVATE1\"]","change":{"actions":["create"]}},
 {"address":"terraform_data.item[\"PRIVATE2\"]","change":{"actions":["create"]}},
 {"address":"terraform_data.swap","change":{"actions":["delete","create"]}},
 {"address":"terraform_data.later","change":{"actions":["update"]}},
 {"address":"terraform_data.idle","change":{"actions":["no-op"]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	input := `{"type":"apply_start","hook":{"resource":{"addr":"terraform_data.item[\"PRIVATE1\"]"},"action":"create"}}
{"type":"apply_start","hook":{"resource":{"addr":"terraform_data.item[\"PRIVATE2\"]"},"action":"create"}}
{"type":"apply_complete","hook":{"resource":{"addr":"terraform_data.item[\"PRIVATE2\"]"},"action":"create","id_value":"PRIVATE"}}
{"type":"apply_complete","hook":{"resource":{"addr":"terraform_data.swap"},"action":"delete"}}
{"type":"apply_errored","hook":{"resource":{"addr":"terraform_data.swap"},"action":"create"}}`
	var out strings.Builder
	s := New(&out, true)
	for i := 0; i < len(input); i += 7 {
		s.Write([]byte(input[i:min(i+7, len(input))]))
	}
	rs := s.Finish(plan, 1)
	data, _ := json.Marshal(rs)
	if out.String() != input || strings.Contains(string(data), "PRIVATE") || rs.Summary() != "✓2 ✗1 ?1 ○1" || rs[0].Status != unknown || rs[1].Status != success || rs[2].Action != "delete" || rs[3].Status != failed || rs[4].Status != notStarted {
		t.Fatal(rs)
	}
}

func TestIncompleteStream(t *testing.T) {
	plan, err := planaudit.Decode(strings.NewReader(`{"planned_values":{},"resource_changes":[{"address":"terraform_data.demo","change":{"actions":["update"]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		line string
		exit int
	}{{"", 1}, {`{"type":"version"}`, 130}, {`{"type":"version"}`, 0}, {"{\"type\":\"version\"}\n{", 1}} {
		s := New(io.Discard, false)
		s.Write([]byte(tc.line))
		if got := s.Finish(plan, tc.exit); len(got) != 1 || got[0].Status != unknown {
			t.Fatal(got)
		}
	}
}

func TestHumanOutput(t *testing.T) {
	var out strings.Builder
	s := New(&out, false)
	s.Write([]byte(`{"type":"outputs","outputs":{"key":{"sensitive":true,"value":"PRIVATE"},"other":{"sensitive":false,"value":42}}}
{"type":"diagnostic","@message":"Error: denied","diagnostic":{"detail":"Check permissions."}}
`))
	if got := out.String(); strings.Contains(got, "PRIVATE") || !strings.Contains(got, "other = 42") || !strings.Contains(got, "Error: denied\nCheck permissions.") {
		t.Fatal("incorrect output or sensitive value")
	}
}
