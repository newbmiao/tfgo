package planaudit

import (
	"slices"
	"strings"
	"testing"
)

func TestReviewGroupsAndPrivacy(t *testing.T) {
	const plan = `{"complete":false,"planned_values":{},
 "configuration":{"root_module":{"resources":[{"address":"azurerm_cdn_frontdoor_origin.demo","expressions":{
 "tls":[{"nested":[{"constant_value":"PRIVATE"}]}],"actions":[],"conditions":[{}],"load_balancing":[{}]}}]}},
 "resource_changes":[
 {"type":"azurerm_cdn_frontdoor_origin_group","address":"azurerm_cdn_frontdoor_origin_group.demo","change":{"actions":["update"],"before":{"id":"/example/groups/blue"},"after":{"id":"/example/groups/blue","name":"blue"}}},
 {"type":"azurerm_cdn_frontdoor_origin","address":"azurerm_cdn_frontdoor_origin.demo[\"instance-1\"]","change":{"actions":["create"],"after":{"cdn_frontdoor_origin_group_id":"/example/groups/blue","name":"one"}}},
 {"type":"azurerm_cdn_frontdoor_origin","address":"azurerm_cdn_frontdoor_origin.demo[\"instance-2\"]","change":{"actions":["delete"],"before":{"cdn_frontdoor_origin_group_id":"/example/groups/blue","name":"two"}}},
 {"type":"azurerm_cdn_frontdoor_security_policy","address":"azurerm_cdn_frontdoor_security_policy.demo","change":{"actions":["update"],"after":{"security_policies":[{"firewall":[{"cdn_frontdoor_firewall_policy_id":"/example/policies/example"}]}]}}},
 {"address":"terraform_data.demo[\"instance-3\"]","change":{"actions":["create"],"after":{"name":"PRIVATE"},"after_sensitive":{"name":true}}},
 {"address":"terraform_data.demo[\"instance-4\"]","change":{"actions":["create"],"after":{"name":"PRIVATE"},"after_sensitive":true}}
 ],"output_changes":{"sample":{"actions":["update"],"before":1,"after":2}}}`
	doc, err := Decode(strings.NewReader(plan))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err = doc.render(&out, "abc123456789", "demo"); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	if strings.Contains(html, "PRIVATE") || strings.Count(html, `class="resource`) != 7 || strings.Count(html, `class="inputs"`) != 2 {
		t.Fatal("bad redaction or duplicate/missing changes")
	}
	for _, text := range []string{"plan incomplete", "azurerm_cdn_frontdoor_origin_group.demo", "<b>one</b>", "<b>two</b>", "output.sample", "<b>#1</b>", "<b>#2</b>", "instance-1", "instance-2", "instance-3", "instance-4"} {
		if !strings.Contains(html, text) {
			t.Errorf("missing %s", text)
		}
	}
	doc.Errored = true
	out.Reset()
	if err = doc.render(&out, "abc123456789", "demo"); err != nil || !strings.Contains(out.String(), "Terraform reported an error") {
		t.Fatal("missing error warning", err)
	}
}

func TestHierarchyAcrossActions(t *testing.T) {
	groups := groupCards([]card{
		{Address: "module.site[0].module.web.terraform_data.first", Action: "create"},
		{Address: "module.site[0].module.web.terraform_data.second", Action: "update"},
		{Address: "module.site[0].module.web.terraform_data.third", Action: "delete"},
		{Address: "module.site[0].module.web.other.demo", Action: "create"},
		{Address: "output.demo", Action: "update"},
	})
	if len(groups) != 2 || groups[0].Title != "module.site" || groups[1].Title != "Outputs" {
		t.Fatal("unexpected module or output grouping")
	}
	web := groups[0].Children[0]
	if web.Title != "module.web" || len(web.Children) != 4 || web.Children[0].Title != "terraform_data" || len(web.Children[0].Cards) != 1 || web.Children[1].Cards[0].Local != "second" {
		t.Fatal("resources split by action or lost hierarchy")
	}
}

func TestBlockHierarchy(t *testing.T) {
	cards := []card{{Address: "domain.demo"}, {Address: "pool.demo"}, {Address: "origin.demo[0]"}, {Address: "route.demo[0]"}, {Address: "route.demo[1]"}}
	roots := bindBlocks(groupCards(cards), moduleConfig{Resources: []resourceConfig{
		{Address: "pool.demo"}, {Address: "domain.demo"},
		{Address: "origin.demo", DependsOn: []string{"pool.demo"}},
		{Address: "route.demo", Expressions: map[string]expression{"ids": {References: []string{"domain.demo.id", "origin.demo[0].id", "origin.demo", "pool.demo"}}}},
	}}.graph())
	if len(roots) != 4 || len(roots[3].Cards) != 2 || len(roots[0].Deps) != 0 {
		t.Fatal("changes duplicated or placed under a prerequisite")
	}
	if !slices.Equal(roots[3].Deps, roots[:3]) || !slices.Equal(roots[2].Deps, roots[1:2]) {
		t.Fatal("incorrect or duplicate dependencies")
	}
	mixed := groupCards(append(cards, card{Address: "route.other"}))
	bindBlocks(mixed, moduleConfig{Resources: []resourceConfig{{Address: "route.demo", DependsOn: []string{"pool.demo"}}, {Address: "pool.demo"}}}.graph())
	if len(mixed[3].Deps) != 1 || len(mixed[4].Deps) != 0 {
		t.Fatal("incorrect same-type block relationship")
	}
}

func TestUnknownProviderUsesDefaultReview(t *testing.T) {
	d := diff{Actions: []string{"create"}, After: map[string]any{
		"priority": 10, "new_attribute": "example", "cdn_frontdoor_origin_group_id": "/example/groups/demo",
	}}
	c := d.card("module.team[*].module.service.future_widget.main[*]", nil)
	c.identify(d)
	if len(c.Fields) != 3 {
		t.Fatal("unexpected provider hints or missing fields")
	}
	groups := groupCards([]card{c})
	for _, title := range []string{"module.team", "module.service", "future_widget"} {
		if len(groups) != 1 || groups[0].Title != title {
			t.Fatalf("expected group %s", title)
		}
		groups = groups[0].Children
	}
}

func TestReviewConfig(t *testing.T) {
	var doc Document
	if err := doc.readReviewConfig(strings.NewReader(`comparisons:
  demo_pool:
    rules: {fields: [name, action]}
    tags: {fields: [key, value]}`)); err != nil || len(doc.comparisons["demo_pool"]) != 2 {
		t.Fatal(err)
	}
	if doc.readReviewConfig(strings.NewReader("bindings: []")) == nil {
		t.Fatal("legacy bindings accepted")
	}
}

func TestGenericDependencies(t *testing.T) {
	const prefix = "demo_"
	domain := prefix + "custom_domain.demo"
	origin := prefix + "origin.demo"
	route := prefix + "route.demo"
	groups := bindBlocks(groupCards([]card{
		{Address: domain}, {Address: origin}, {Address: route + "[0]"}, {Address: route + "[1]"},
	}), moduleConfig{Resources: []resourceConfig{
		{Address: domain}, {Address: origin},
		{Address: route, DependsOn: []string{domain, domain + ".id", route, "missing.demo"}, Each: expression{References: []string{origin}}},
	}}.graph())
	if len(groups) != 3 {
		t.Fatal("expected three resource types")
	}
	kids := groups
	if kids[2].Title != "demo_route" || len(kids[2].Cards) != 2 || !slices.Equal(kids[2].Deps, kids[:2]) || len(kids[0].Deps)+len(kids[1].Deps) != 0 {
		t.Fatal("dependencies must appear once on the consuming resource group")
	}
}

func TestInstanceBranches(t *testing.T) {
	const plan = `{"planned_values":{},"resource_changes":[
 {"address":"module.a.demo_root.r","change":{"actions":["delete"],"before":{"id":"root"}}},
 {"address":"module.b.demo_node.n[0]","change":{"actions":["delete"],"before":{"id":"left","root_id":"root"}}},
 {"address":"module.b.demo_node.n[1]","change":{"actions":["delete"],"before":{"id":"right","root_id":"root"}}},
 {"address":"module.c.demo_leaf.l","change":{"actions":["delete"],"before":{"node_id":"left","root_id":"root"}}}
 ]}`
	for _, ambiguous := range []bool{false, true} {
		input := plan
		if ambiguous {
			input = strings.Replace(input, `"node_id":"left"`, `"node_ids":["left","right"]`, 1)
		}
		d, err := Decode(strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := d.render(&out, "abc", "demo"); err != nil {
			t.Fatal(err)
		}
		s := out.String()
		if strings.Count(s, `data-kind="delete"`) != 4 {
			t.Fatal("lost changes")
		}
		if ambiguous {
			if strings.Contains(s, "--depth:2\"") {
				t.Fatal("ambiguous child nested")
			}
		} else if !strings.Contains(s, "--depth:2\"") || strings.Index(s, "--depth:2\"") > strings.LastIndex(s, "--depth:1\"") {
			t.Fatal("expected leaf immediately after first branch")
		}
	}
}

func TestReviewOwnershipConflict(t *testing.T) {
	d, err := Decode(strings.NewReader(`{"planned_values":{},"resource_changes":[
 {"address":"demo.binding","change":{"actions":["create"],"after":{"id":"shared","target_id":"shared"}}},
 {"address":"demo.user","change":{"actions":["create"],"after":{"name":"consumer","parent_id":"shared"}}}
 ]}`))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := d.render(&out, "abc", "demo"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Ambiguous resource IDs") || strings.Contains(out.String(), "--depth:1\"") {
		t.Fatal("incorrect binding ownership")
	}
}
