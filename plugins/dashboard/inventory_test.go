package dashboard

import (
	"encoding/json"
	"github.com/newbmiao/tfgo/internal/core"
	"strings"
	"testing"
)

func TestProjectedResources(t *testing.T) {
	var s localState
	if err := json.Unmarshal([]byte(`{"resources":[
 {"mode":"managed","type":"azurerm_role_assignment","name":"role","instances":[{"dependencies":["azapi_resource.demo"],"attributes":{"role_definition_name":"Reader","scope":"/subscriptions/example/resourceGroups/demo"}},{"attributes":{"scope":"/subscriptions/example/resourceGroups/PRIVATE"},"sensitive_attributes":[[{"value":"scope"}]]}]},
 {"mode":"managed","type":"azapi_resource","name":"demo","instances":[{"attributes":{"type":"Example/workers@1","id":"/subscriptions/example/resourceGroups/demo"}}]},
 {"mode":"managed","type":"azurerm_network_security_rule","name":"rule","instances":[{"attributes":{"id":"/subscriptions/example/networkSecurityGroups/group/securityRules/rule","destination_port_ranges":["443","500-501"]}}]},
 {"mode":"managed","type":"azurerm_network_security_group","name":"group","instances":[{"attributes":{"id":"/subscriptions/example/networkSecurityGroups/group","location":"west"}}]}
 ]}`), &s); err != nil {
		t.Fatal(err)
	}
	rows := s.snapshot(map[string]resourceRule{
		"azurerm_role_assignment":        {Name: core.FieldPath{"role_definition_name"}, Target: core.FieldPath{"scope"}, Segment: "last"},
		"azapi_resource":                 {TypeField: core.FieldPath{"type"}},
		"azurerm_network_security_rule":  {Network: "rule"},
		"azurerm_network_security_group": {Network: "group"},
	}).Rows
	data, _ := json.Marshal(rows)
	for _, v := range []string{`"target":"demo"`, `"deps":[2]`, `"Example/workers"`, `"443, 500-501"`} {
		if !strings.Contains(string(data), v) {
			t.Fatal(v)
		}
	}
	if rows[3][4] != "west" || strings.Contains(string(data), "PRIVATE") || strings.Contains(string(data), "/subscriptions/") {
		t.Fatal("region or redaction")
	}
}
func TestInternalClassification(t *testing.T) {
	var s localState
	if err := json.Unmarshal([]byte(`{"resources":[{"mode":"managed","type":"demo_action","instances":[{}]}]}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.snapshot(nil).Rows[0][0] != 0 || s.snapshot(map[string]resourceRule{"demo_action": {Internal: true}}).Rows[0][0] != 2 {
		t.Fatal("internal resource classification")
	}
}
func TestOutputProjection(t *testing.T) {
	p := projections{Nested: map[string][]string{"workloads": {"environment", "network_exposure"}}, Scalars: []string{"notes"}, Multiline: []string{"notes"}}
	if p.project("notes", "line one\nline two") == nil || p.project("notes", "line one\nBearer test") != nil {
		t.Fatal("multiline filtering")
	}
	v := p.project("workloads", object{"worker": object{"environment": "test", "network_exposure": "internal"}})
	if v == nil || v.(object)["partial"] != false {
		t.Fatal(v)
	}
}

func TestDefaultResourceName(t *testing.T) {
	var state localState
	if err := json.Unmarshal([]byte(`{"resources":[{"mode":"managed","type":"future_widget","name":"demo","instances":[{"attributes":{"name":"example"}},{"attributes":{"name":"hidden"},"sensitive_attributes":[[{"value":"name"}]]}]}]}`), &state); err != nil {
		t.Fatal(err)
	}
	record := state.snapshot(nil)
	resolve([]*snapshot{record})
	rows := record.Rows
	if rows[0][2] != "example" || rows[1][2] != "" {
		t.Fatal("generic name or sensitive filtering")
	}
}

func TestDashboardPaths(t *testing.T) {
	var rule resourceRule
	if err := core.DecodeSettings(strings.NewReader("target: links.*.name"), &rule); err != nil {
		t.Fatal(err)
	}
	attrs := object{"links": []any{object{}, object{"name": "pool"}}}
	if links(rule, attrs)["target"] != "pool" {
		t.Fatal("missing nested target")
	}
	attrs["links"] = []any{object{"name": "first"}, object{"name": "other"}}
	if links(rule, attrs)["target"] != "" {
		t.Fatal("ambiguous target")
	}
}

func TestCrossModuleStateGraph(t *testing.T) {
	var state localState
	if err := json.Unmarshal([]byte(`{"resources":[
 {"mode":"managed","module":"module.source[\"x.y\"]","type":"demo_pool","name":"main","instances":[{"attributes":{"id":"demo-id"}}]},
 {"mode":"managed","module":"module.app[0]","type":"demo_node","name":"main","instances":[{"dependencies":["module.source.demo_pool.main"],"attributes":{}}]},
 {"mode":"managed","type":"demo_worker","name":"other","instances":[{"attributes":{"links":[{"pool_id":"demo-id"}]}}]}
 ]}`), &state); err != nil {
		t.Fatal(err)
	}
	record := state.snapshot(nil)
	resolve([]*snapshot{record})
	rows := record.Rows
	for i, key := range []string{"deps", "idDeps"} {
		got, _ := rows[i+1][7].(object)[key].([]int)
		if len(got) != 1 || got[0] != 0 {
			t.Fatalf("%s: %v", key, got)
		}
	}
}

func TestDashboardInstanceHierarchy(t *testing.T) {
	var state localState
	if err := json.Unmarshal([]byte(`{"resources":[
	{"mode":"managed","module":"module.a","type":"demo_root","name":"r","instances":[{"attributes":{"id":"first"}},{"attributes":{"id":"second"}}]},
	{"mode":"managed","module":"module.b","type":"demo_child","name":"c","instances":[{"attributes":{"id":"middle","parent_id":"second"}}]},
	{"mode":"managed","type":"demo_leaf","name":"l","instances":[{"attributes":{"root_id":"second","nested":[{"child_id":"middle"}]}}]}
	]}`), &state); err != nil {
		t.Fatal(err)
	}
	record := state.snapshot(nil)
	resolve([]*snapshot{record})
	rows := record.Rows
	for i, row := range rows {
		info := row[7].(object)
		if i == 0 {
			if info["tree"] != nil {
				t.Fatal("unreferenced instance grouped")
			}
		} else if info["tree"] != 1 || info["depth"] != i-1 {
			t.Fatalf("row %d: %v", i, info)
		}
	}
}

func TestRebuildAcrossCachedStates(t *testing.T) {
	makeState := func(attrs object) *snapshot {
		var s localState
		if err := json.Unmarshal([]byte(`{"resources":[{"mode":"managed","type":"demo","name":"same","instances":[{}]}]}`), &s); err != nil {
			t.Fatal(err)
		}
		s.Resources[0].Instances[0].Attributes = attrs
		return s.snapshot(nil)
	}
	root := makeState(object{"id": "source-id"})
	child := makeState(object{"nested": []any{object{"source_ids": []any{"source-id"}}}})
	resolve([]*snapshot{root, child})
	raw, err := json.Marshal(child)
	if err != nil || strings.Contains(string(raw), "source-id") {
		t.Fatal("unprojected cache ID", err)
	}
	var cached snapshot
	if err = json.Unmarshal(raw, &cached); err != nil {
		t.Fatal(err)
	}
	info := cached.Rows[0][7].(object)
	resolve([]*snapshot{&cached, root})
	if ids, ok := info["idDeps"].([]int); !ok || len(ids) != 1 || ids[0] != 1 || info["tree"] != 1 || info["depth"] != 1 {
		t.Fatal("stale offsets", info)
	}
	for _, states := range [][]*snapshot{{root, &cached, makeState(object{"id": "source-id"})}, {&cached}} {
		resolve(states)
		if info["tree"] != nil || info["depth"] != nil || info["idDeps"] != nil {
			t.Fatal("ambiguous or removed owner", info)
		}
	}
}

func TestCachedExternalReference(t *testing.T) {
	record := func(attrs string) *snapshot {
		var state localState
		if err := json.Unmarshal([]byte(`{"resources":[{"mode":"managed","type":"demo","name":"same","instances":[{"attributes":`+attrs+`}]}]}`), &state); err != nil {
			t.Fatal(err)
		}
		return state.snapshot(nil)
	}
	a := record(`{"target_id":"external"}`)
	b := record(`{"nested":[{"other_ids":["external","external"]}]}`)
	info := a.Rows[0][7].(object)
	resolve([]*snapshot{a, b})
	if info["shared"] != nil || info["idDeps"] != nil {
		t.Fatal("wrong projection", info)
	}
	resolve([]*snapshot{a, b, record(`{"id":"external"}`)})
	if info["shared"] != nil || info["idDeps"] == nil {
		t.Fatal("missing managed owner", info)
	}
	resolve([]*snapshot{a})
	if info["idDeps"] != nil || info["shared"] != nil {
		t.Fatal("stale links", info)
	}
}
