package planaudit

import (
	"slices"
	"strings"

	"github.com/newbmiao/tfgo/internal/resourcegraph"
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
	deps := dependencies{refs: map[string][]string{}, blocks: map[string]bool{}, modules: map[string][]string{}}
	deps.visit(root, "", nil)
	g := resourcegraph.New()
	for block := range deps.blocks {
		deps.link(g, block)
	}
	return g
}

type dependencies struct {
	refs    map[string][]string
	blocks  map[string]bool
	modules map[string][]string
}

func (deps dependencies) add(key, prefix string, values []string, explicit bool) {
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
		deps.refs[key] = append(deps.refs[key], prefix+strings.Join(parts[:n], "."))
	}
}

func (deps dependencies) visit(m moduleConfig, prefix string, inherited []string) []string {
	var members []string
	for _, r := range m.Resources {
		key := prefix + resourcegraph.Block(r.Address)
		deps.blocks[key] = true
		members = append(members, key)
		deps.refs[key] = append(deps.refs[key], inherited...)
		deps.add(key, prefix, r.DependsOn, true)
		deps.add(key, prefix, r.Each.References, false)
		deps.add(key, prefix, r.Count.References, false)
		for _, e := range r.Expressions {
			deps.add(key, prefix, e.References, false)
		}
	}
	for name, out := range m.Outputs {
		key := prefix + name
		deps.add(key, prefix, out.Value.References, false)
		deps.add(key, prefix, out.DependsOn, true)
	}
	for name, call := range m.Calls {
		if call.Module == nil {
			continue
		}
		key := prefix + "module." + name
		for k, e := range call.Expressions {
			deps.add(key+".var."+k, prefix, e.References, false)
		}
		deps.add(key, prefix, call.DependsOn, true)
		deps.add(key, prefix, call.Each.References, false)
		deps.add(key, prefix, call.Count.References, false)
		inheritedRefs := slices.Concat(inherited, deps.refs[key])
		deps.modules[key] = deps.visit(*call.Module, key+".", inheritedRefs)
		members = append(members, deps.modules[key]...)
	}
	return members
}

func (deps dependencies) link(g *resourcegraph.Graph, block string) {
	seen := map[string]bool{}
	var resolve func(string)
	resolve = func(ref string) {
		if seen[ref] {
			return
		}
		seen[ref] = true
		if deps.blocks[ref] {
			g.Link(block, ref)
			return
		}
		if members, ok := deps.modules[ref]; ok {
			for _, member := range members {
				g.Link(block, member)
			}
			return
		}
		for _, next := range deps.refs[ref] {
			resolve(next)
		}
	}
	for _, ref := range deps.refs[block] {
		resolve(ref)
	}
}
