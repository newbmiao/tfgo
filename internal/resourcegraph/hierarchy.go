package resourcegraph

// Node indexes refer to input order. A negative root means ambiguous ancestry.
type Node struct {
	Ambiguous        int
	Root, Depth      int
	Inputs, Children []int
}

// Hierarchy preserves all inputs and nests each node under its unique deepest input.
func (g *Graph) Hierarchy(addresses []string) []Node {
	byAddress := map[string]int{}
	for i, c := range addresses {
		byAddress[c] = i
	}
	nodes := make([]Node, len(addresses))
	parents := make([][]int, len(addresses))
	for i, c := range addresses {
		for _, ref := range g.dependencies(c, &nodes[i]) {
			if j, ok := byAddress[ref]; ok {
				parents[i] = append(parents[i], j)
			}
		}
	}
	// A dependency tree is safe only if all immediate inputs lead to one root.
	roots := map[int]int{}
	depth := make([]int, len(addresses))
	children := make([][]int, len(addresses))
	var root func(int) int
	root = func(i int) int {
		if r, ok := roots[i]; ok {
			return r
		}
		roots[i] = -1
		r := i
		for _, j := range parents[i] {
			next := root(j)
			if next < 0 || (r != i && r != next) {
				return -1
			}
			r = next
			depth[i] = max(depth[i], depth[j]+1)
		}
		parent := -1
		for _, j := range parents[i] {
			if depth[j]+1 == depth[i] {
				if parent >= 0 {
					return -1
				}
				parent = j
			}
		}
		if parent >= 0 {
			children[parent] = append(children[parent], i)
		}
		roots[i] = r
		return r
	}
	for i := range addresses {
		root(i)
	}
	for i := range nodes {
		nodes[i].Root, nodes[i].Depth = roots[i], depth[i]
		nodes[i].Inputs, nodes[i].Children = parents[i], children[i]
	}
	return nodes
}
