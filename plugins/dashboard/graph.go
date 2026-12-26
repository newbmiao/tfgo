package dashboard

import (
	"strconv"

	"github.com/newbmiao/tfgo/internal/resourcegraph"
)

type snapshot struct {
	Time    string  `json:"time"`
	Outputs [][]any `json:"outputs"`
	Rows    [][]any `json:"rows"`
	Inputs  []input `json:"inputs"`
	Start   int     `json:"start"`
	Stale   bool    `json:"stale,omitempty"`
}

type input struct {
	resourcegraph.References
	Local []int `json:"local,omitempty"`
}

type inventoryData map[string]map[string]*snapshot

// Cached rows must be safe to index before rebuilding the graph.
func (s *snapshot) valid() bool {
	if len(s.Inputs) != len(s.Rows) {
		return false
	}
	for i, row := range s.Rows {
		if len(row) != 8 {
			return false
		}
		if info, _ := row[7].(object); info == nil {
			return false
		}
		for _, j := range s.Inputs[i].Local {
			if j < 0 || j >= len(s.Rows) {
				return false
			}
		}
	}
	return true
}

// Allocate a disjoint range per state on every render. Only state-local
// positions and projected IDs survive cache reuse.
func resolve(states []*snapshot) {
	graph := resourcegraph.NewInstances()
	var addresses []string
	var infos []object
	for _, state := range states {
		state.Start = len(addresses)
		for i, in := range state.Inputs {
			addr := strconv.Itoa(len(addresses))
			addresses = append(addresses, addr)
			infos = append(infos, state.Rows[i][7].(object))
			graph.Register(addr, in.References)
			for _, j := range in.Local {
				graph.Link(addr, strconv.Itoa(state.Start+j))
			}
		}
	}
	for i, node := range graph.Hierarchy(addresses) {
		info := infos[i]
		delete(info, "ambiguous")
		if node.Ambiguous > 0 {
			info["ambiguous"] = node.Ambiguous
		}
		delete(info, "tree")
		delete(info, "depth")
		delete(info, "idDeps")
		if node.Root >= 0 && (node.Depth > 0 || len(node.Children) > 0) {
			info["tree"] = node.Root
			info["depth"] = node.Depth
		}
		var ids []int
		for _, j := range node.Inputs {
			if !graph.Explicit(addresses[i], addresses[j]) {
				ids = append(ids, j)
			}
		}
		if len(ids) > 0 {
			info["idDeps"] = ids
		}
	}
}
