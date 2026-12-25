package planaudit

import (
	"slices"
	"strings"
	"testing"
)

func TestCrossModuleReferences(t *testing.T) {
	doc, err := Decode(strings.NewReader(`{"planned_values":{},"configuration":{"root_module":{
 "resources":[{"address":"demo_network.base"}],
 "module_calls":{
 "source":{"module":{"resources":[{"address":"demo_pool.main"},{"address":"demo_pool.other"}],
 "outputs":{"pool":{"expression":{"references":["demo_pool.main.id","demo_pool.main"]}}}}},
 "consumer":{"expressions":{"input":{"references":["module.source[\"a.b\"].pool","module.source"]}},
 "depends_on":["demo_network.base"],
 "module":{"module_calls":{"nested":{"expressions":{"pool":{"references":["var.input"]}},
 "module":{"resources":[{"address":"demo_node.main","expressions":{"settings":[{"pool_id":{"references":["var.pool"]}}]}}]}}}}}
 }}}}`))
	if err != nil {
		t.Fatal(err)
	}
	graph := doc.Configuration.Root.graph()
	got := graph.Dependencies(`module.consumer[0].module.nested.demo_node.main["east.1"]`)
	if !slices.Equal(got, []string{"demo_network.base", "module.source.demo_pool.main"}) {
		t.Fatal(got)
	}
}
