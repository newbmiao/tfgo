package planaudit

import (
	"github.com/newbmiao/tfgo/internal/resourcegraph"
	"strings"
)

type moduleConfig struct {
	Resources []resourceConfig
	Calls     map[string]struct {
		Module      *moduleConfig
		Expressions map[string]expression
		DependsOn   []string   `json:"depends_on"`
		Each        expression `json:"for_each_expression"`
		Count       expression `json:"count_expression"`
	} `json:"module_calls"`
	Outputs map[string]struct {
		Value     expression `json:"expression"`
		DependsOn []string   `json:"depends_on"`
	}
}

// Resolve module inputs and outputs as aliases. A bare module reference
// accompanying a specific output must not link every sibling resource.
func (root moduleConfig) graph() *resourcegraph.Graph {
	g := resourcegraph.New()
	refs := map[string][]string{}
	blocks := map[string]bool{}
	modules := map[string][]string{}
	add := func(key, prefix string, values []string, explicit bool) {
		for _, v := range values {
			parts := strings.Split(resourcegraph.Block(v), ".")
			if len(parts) < 2 {
				continue
			}
			n := 2
			switch parts[0] {
			case "module", "data":
				if len(parts) > 2 {
					n = 3
				} else if !explicit {
					continue
				}
			case "local", "each", "count", "path", "terraform":
				continue
			}
			refs[key] = append(refs[key], prefix+strings.Join(parts[:n], "."))
		}
	}
	var visit func(moduleConfig, string, []string) []string
	visit = func(m moduleConfig, prefix string, inherited []string) []string {
		var members []string
		for _, r := range m.Resources {
			key := prefix + resourcegraph.Block(r.Address)
			blocks[key] = true
			members = append(members, key)
			refs[key] = append(refs[key], inherited...)
			add(key, prefix, r.DependsOn, true)
			add(key, prefix, r.Each.References, false)
			add(key, prefix, r.Count.References, false)
			for _, e := range r.Expressions {
				add(key, prefix, e.References, false)
			}
		}
		for name, out := range m.Outputs {
			key := prefix + name
			add(key, prefix, out.Value.References, false)
			add(key, prefix, out.DependsOn, true)
		}
		for name, call := range m.Calls {
			if call.Module == nil {
				continue
			}
			key := prefix + "module." + name
			for k, e := range call.Expressions {
				add(key+".var."+k, prefix, e.References, false)
			}
			add(key, prefix, call.DependsOn, true)
			add(key, prefix, call.Each.References, false)
			add(key, prefix, call.Count.References, false)
			deps := append(append([]string{}, inherited...), refs[key]...)
			modules[key] = visit(*call.Module, key+".", deps)
			members = append(members, modules[key]...)
		}
		return members
	}
	visit(root, "", nil)
	for block := range blocks {
		seen := map[string]bool{}
		var resolve func(string)
		resolve = func(ref string) {
			if seen[ref] {
				return
			}
			seen[ref] = true
			if blocks[ref] {
				g.Link(block, ref)
				return
			}
			if members, ok := modules[ref]; ok {
				for _, member := range members {
					g.Link(block, member)
				}
				return
			}
			for _, next := range refs[ref] {
				resolve(next)
			}
		}
		for _, ref := range refs[block] {
			resolve(ref)
		}
	}
	return g
}
