package planaudit

import (
	"slices"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/testutil"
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
	doc := decodePlan(t, plan)
	html := renderReview(t, doc)
	if strings.Contains(html, "PRIVATE") || strings.Count(html, `class="resource`) != 7 || strings.Count(html, `class="inputs"`) != 2 {
		t.Fatal("bad redaction or duplicate/missing changes")
	}
	for _, text := range []string{"plan incomplete", "azurerm_cdn_frontdoor_origin_group.demo", "<b>one</b>", "<b>two</b>", "output.sample", "<b>#1</b>", "<b>#2</b>", "instance-1", "instance-2", "instance-3", "instance-4"} {
		if !strings.Contains(html, text) {
			t.Errorf("missing %s", text)
		}
	}
	doc.Errored = true
	if !strings.Contains(renderReview(t, doc), "Terraform reported an error") {
		t.Fatal("missing error warning")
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
	cards := []card{
		{Address: "domain.demo"}, {Address: "pool.demo"}, {Address: "origin.demo[0]"},
		{Address: "route.demo[0]"}, {Address: "route.demo[1]"}, {Address: "route.other"},
	}
	cfg := moduleConfig{Resources: []resourceConfig{
		{Address: "pool.demo"}, {Address: "domain.demo"},
		{Address: "origin.demo", DependsOn: []string{"pool.demo"}},
		{Address: "route.demo",
			DependsOn:   []string{"domain.demo", "domain.demo.id", "route.demo", "missing.demo"},
			Each:        expression{References: []string{"pool.demo"}},
			Expressions: map[string]expression{"ids": {References: []string{"origin.demo[0].id", "origin.demo"}}},
		},
	}}
	roots := bindBlocks(groupCards(cards), cfg.graph())
	if len(roots) != 5 || roots[3].Title != "route.demo" || len(roots[3].Cards) != 2 {
		t.Fatal("expected one group per block, with both route instances together")
	}
	for _, i := range []int{0, 1, 4} {
		if len(roots[i].Deps) != 0 {
			t.Fatalf("unexpected dependencies on block %d", i)
		}
	}
	if !slices.Equal(roots[3].Deps, roots[:3]) || !slices.Equal(roots[2].Deps, roots[1:2]) {
		t.Fatal("incorrect or duplicate dependencies")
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
	a := testutil.Open(t, t.TempDir())
	testutil.Must(t, a.MkdirAll("tf/customize", 0700))
	load := func(raw string) error {
		testutil.Must(t, a.WriteFile(reviewFile, []byte(raw), 0600))
		return doc.LoadReviewConfig(a.Root)
	}
	if err := load(`comparisons:
  demo_pool:
    rules: {fields: [name, action]}
    tags: {fields: [key, value]}`); err != nil || len(doc.comparisons["demo_pool"]) != 2 {
		t.Fatal(err)
	}
	if load("bindings: []") == nil {
		t.Fatal("legacy bindings accepted")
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
		d := decodePlan(t, input)
		s := renderReview(t, d)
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
	d := decodePlan(t, `{"planned_values":{},"resource_changes":[
 {"address":"demo.binding","change":{"actions":["create"],"after":{"id":"shared","target_id":"shared"}}},
 {"address":"demo.user","change":{"actions":["create"],"after":{"name":"consumer","parent_id":"shared"}}}
 ]}`)
	html := renderReview(t, d)
	if strings.Contains(html, "Ambiguous resource IDs") || strings.Contains(html, "--depth:1\"") {
		t.Fatal("incorrect binding ownership")
	}
}
