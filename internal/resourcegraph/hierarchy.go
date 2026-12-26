package resourcegraph

// Node indexes refer to input order. A negative root means ambiguous ancestry.
type Node struct {
	Ambiguous        int
	Root, Depth      int
	Inputs, Children []int
}

// Hierarchy preserves all inputs and nests each node under its unique deepest input.
func (g *Graph) Hierarchy(addresses []string) []Node {
	byAddress := make(map[string]int, len(addresses))
	for i, c := range addresses {
		byAddress[c] = i
	}
	nodes := make([]Node, len(addresses))
	const unvisited = -2
	for i, c := range addresses {
		nodes[i].Root = unvisited
		for _, ref := range g.dependencies(c, &nodes[i]) {
			if j, ok := byAddress[ref]; ok {
				nodes[i].Inputs = append(nodes[i].Inputs, j)
			}
		}
	}
	// A dependency tree is safe only if all immediate inputs lead to one root.
	var root func(int) int
	root = func(i int) int {
		n := &nodes[i]
		if n.Root != unvisited {
			return n.Root
		}
		// A back edge encounters -1 and marks the entire cycle ambiguous.
		n.Root = -1
		ancestor, parent := i, -1
		for _, j := range n.Inputs {
			next := root(j)
			if next < 0 || (ancestor != i && ancestor != next) {
				return -1
			}
			ancestor = next
			depth := nodes[j].Depth + 1
			if depth > n.Depth {
				parent, n.Depth = j, depth
			} else if depth == n.Depth {
				parent = -1
			}
		}
		if len(n.Inputs) > 0 {
			if parent < 0 {
				return -1
			}
			nodes[parent].Children = append(nodes[parent].Children, i)
		}
		n.Root = ancestor
		return ancestor
	}
	for i := range nodes {
		root(i)
	}
	return nodes
}
