package resourcegraph

import "testing"

func TestAmbiguousHierarchy(t *testing.T) {
	g := NewInstances()
	g.Link("a", "b")
	g.Link("b", "a")
	g.Link("c", "d")
	g.Link("c", "e")
	g.Link("f", "c")
	nodes := g.Hierarchy([]string{"a", "b", "c", "d", "e", "f"})
	for _, i := range []int{0, 1, 2, 5} {
		if nodes[i].Root != -1 || len(nodes[i].Inputs) == 0 {
			t.Fatalf("node %d: %+v", i, nodes[i])
		}
	}
}

func TestOnlyManagedOwnersAreParents(t *testing.T) {
	g := NewInstances()
	g.Register("a", References{ID: "external", Alias: true, Refs: []string{"external", "twice", "twice", "tie"}})
	g.Register("b", References{ID: "external", Alias: true})
	g.Register("c", References{Refs: []string{"external", "tie"}})
	g.Register("left", References{ID: "tie"})
	g.Register("right", References{ID: "tie"})
	keys := []string{"a", "b", "c", "left", "right"}
	nodes := g.Hierarchy(keys)
	for i, n := range nodes[:3] {
		if n.Root != i || len(n.Inputs) != 0 || n.Depth != 0 {
			t.Fatalf("unexpected node %d: %+v", i, n)
		}
	}
	if nodes[0].Ambiguous != 1 || nodes[2].Ambiguous != 1 {
		t.Fatal("expected ambiguous owners")
	}
	g.Register("owner", References{ID: "external"})
	nodes = g.Hierarchy(append(keys, "owner"))
	if nodes[2].Root != 5 || len(nodes[1].Inputs) != 0 {
		t.Fatal("incorrect ownership after registering owner")
	}
}
