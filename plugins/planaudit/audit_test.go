package planaudit

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/newbmiao/tfgo/internal/testutil"
)

func TestAuditRetentionBoundary(t *testing.T) {
	a := testutil.Open(t, t.TempDir())
	testutil.Must(t, a.Prepare("plans"))
	a.Now = time.Date(2026, 1, 7, 12, 0, 0, 0, a.Zone)
	a.RunLog.RetentionDays = 7
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, a.Zone)
	old := start.Add(-time.Second)
	for _, tc := range []struct {
		name string
		at   time.Time
		keep bool
	}{
		{"abc123456789.plan.json", old, false},
		{"infra.demo.test.apply.20251231-235959.abc123456789.review.html", old, false},
		{"base.demo.plan.20260101-000000.bbc123456789.review.html", start, true},
		{"bbc123456789.plan.json", start, true},
		{"manual.review.html", old, true}, {"manual.plan.json", old, true}, {"saved.tfplan", old, true}, {"saved.txt", old, true},
	} {
		path := filepath.Join(a.Name(), Native, tc.name)
		testutil.Must(t, os.WriteFile(path, nil, 0600))
		testutil.Must(t, os.Chtimes(path, tc.at, tc.at))
		testutil.Must(t, Rotate(a))
		if _, err := os.Stat(path); (err == nil) != tc.keep || err != nil && !os.IsNotExist(err) {
			t.Fatalf("unexpected retention for %s: %v", tc.name, err)
		}
	}
}

func decodePlan(t *testing.T, data string) *Document {
	t.Helper()
	doc, err := Decode(strings.NewReader(data))
	testutil.Must(t, err)
	return doc
}

func renderReview(t *testing.T, doc *Document) string {
	t.Helper()
	var out strings.Builder
	testutil.Must(t, doc.render(&out, "abc123456789", "demo", nil))
	return out.String()
}

func TestDecodedPlanReview(t *testing.T) {
	doc := decodePlan(t, `{"planned_values":{},"resource_drift":[{"address":"terraform_data.refresh_only","change":{"actions":["update"],"after":{"count":42}}}],"resource_changes":[{"address":"terraform_data.demo","change":{"actions":["delete","create"],"after":{"password":"PRIVATE","count":23},"after_sensitive":{"count":true,"password":true}}}]}`)
	if changes, yes, err := doc.Analyze(); err != nil || !yes || len(changes.Replace) != 1 || changes.Replace[0] != "terraform_data.demo" {
		t.Fatal(yes, err)
	}
	html := renderReview(t, doc)
	if strings.Contains(html, "refresh_only") {
		t.Fatal("refresh drift appeared in the planned changes review")
	}
	if !strings.Contains(html, "terraform_data.demo") || !strings.Contains(html, "Sensitive") || strings.Contains(html, "PRIVATE") || strings.Contains(html, ">23<") {
		t.Fatal("missing changes or unmasked values")
	}
	for _, tc := range []struct {
		json             string
		changed, invalid bool
	}{
		{`{"planned_values":{},"output_changes":{"v":{"actions":["update"]}}}`, true, false},
		{`{"planned_values":{},"resource_changes":[{"change":{"actions":["no-op"]}}]}`, false, false},
		{`{"planned_values":{},"resource_changes":[{"change":{"actions":["unsupported"]}}]}`, false, true},
	} {
		d := decodePlan(t, tc.json)
		if _, yes, err := d.Analyze(); yes != tc.changed || (err != nil) != tc.invalid {
			t.Fatalf("unexpected result %t %v", yes, err)
		}
	}
}

func TestNestedReview(t *testing.T) {
	d := diff{Before: map[string]any{"rules": []any{map[string]any{"name": "previous", "enabled": true}}},
		After:   map[string]any{"rules": []any{map[string]any{"name": "current", "enabled": true, "location": "restricted"}}, "input": `{"name":"public","password":"PRIVATE"}`},
		NewMask: map[string]any{"rules": []any{map[string]any{"location": true}}},
		Unknown: map[string]any{"rules": []any{map[string]any{"count": true}}}}
	got := d.card("example.test", nil).Fields
	want := []field{{"input.name", "—", "public"}, {"input.password", "—", "PRIVATE"}, {"rules[0].count", "—", "Known after apply"}, {"rules[0].location", "Sensitive", "Sensitive"}, {"rules[0].name", "previous", "current"}}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestReviewPreview(t *testing.T) {
	entry := func(name string) any {
		return map[string]any{"selector": name, "operator": "Equals", "match_variable": "RequestBodyJsonArgNames"}
	}
	d := diff{Before: []any{entry("a"), entry("a")}, After: []any{entry("a"), entry("b")}}
	cmp := comparisons{"exclusion": {Fields: []string{"selector", "operator", "match_variable"}}}
	row, ok := cmp.compare("managed_rule[0].exclusion", d)
	if !ok || !strings.HasPrefix(row.Before, "a · Equals") || !strings.HasPrefix(row.After, "b · Equals") {
		t.Fatal(row)
	}
	d.NewMask = []any{map[string]any{"selector": true}}
	if _, ok := cmp.compare("managed_rule[0].exclusion", d); ok {
		t.Fatal("masked preview")
	}
	doc := decodePlan(t, `{"planned_values":{},"configuration":{"root_module":{"resources":[{"address":"route.demo","expressions":{"rule_set_id":{"references":["rules.demo","each.key"]}}}]}},"resource_changes":[{"address":"rules.demo[\"a\"]","change":{"after":{"name":"headers"},"after_unknown":{"id":true}}}]}`)
	for _, hide := range []bool{false, true} {
		doc.Resources[0].Change.NewMask = map[string]any{"name": hide}
		c := card{Fields: []field{{"rule_set_id", "—", "Known after apply"}}}
		doc.hints()(`route.demo["a"]`, &c)
		if strings.Contains(c.Fields[0].After, "headers") == hide {
			t.Fatal(c)
		}
	}
}
