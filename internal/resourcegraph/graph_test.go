package resourcegraph

import (
	"slices"
	"testing"
)

func TestDependencies(t *testing.T) {
	g := New()
	observe := func(addr string, v, m, u any) { g.Register(addr, Extract(v, m, u, nil)) }
	for _, id := range []string{"one", "two", "duplicate", "hidden", "unknown"} {
		observe("demo."+id, map[string]any{"id": id}, nil, nil)
	}
	observe("demo.other", map[string]any{"id": "duplicate"}, nil, nil)
	g.Link("module.app.demo.user", "demo.one")
	observe(`module.app["a.b"].demo.user[0]`, map[string]any{
		"settings":  []any{map[string]any{"pool_ids": []any{"one", "two", "duplicate"}}},
		"secret_id": "hidden", "pending_id": "unknown",
	}, map[string]any{"secret_id": true}, map[string]any{"pending_id": true})
	if got := g.Dependencies("module.app.demo.user"); !slices.Equal(got, []string{"demo.one", "demo.two"}) {
		t.Fatal(got)
	}
}

func TestOwnership(t *testing.T) {
	const id = "/objects/blue"
	type obj = map[string]any
	independent := obj{"id": id, "name": "blue"}
	alias := obj{"id": id, "name": "blue", "target_id": id}
	binding := obj{"id": id, "subject": obj{"id": id}}
	for _, tt := range []struct {
		name      string
		values    []obj
		explicit  string
		want      []int
		ambiguous int
	}{
		{"reference before owner", []obj{alias, independent}, "", []int{2}, 0},
		{"owner before reference", []obj{independent, alias}, "", []int{1}, 0},
		{"name breaks tie", []obj{obj{"id": id}, independent}, "", []int{2}, 0},
		{"nested references only", []obj{binding, binding}, "", nil, 0},
		{"alias alone", []obj{alias}, "", nil, 0},
		{"tie", []obj{independent, independent}, "", nil, 1},
		{"explicit wins", []obj{independent, alias}, "b", []int{2}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, g := range []*Graph{New(), NewInstances()} {
				keys := []string{"consumer", "a", "b"}[:1+len(tt.values)]
				g.Register(keys[0], Extract(obj{"nested": obj{"target_ids": []any{id, id}}}, nil, nil, nil))
				for i, v := range tt.values {
					g.Register(keys[i+1], Extract(v, nil, nil, nil))
				}
				if tt.explicit != "" {
					g.Link(keys[0], tt.explicit)
				}
				got := g.Hierarchy(keys)[0]
				if !slices.Equal(got.Inputs, tt.want) || got.Ambiguous != tt.ambiguous {
					t.Fatalf("%+v", got)
				}
			}
		})
	}
}

func TestOwnershipMasks(t *testing.T) {
	type obj = map[string]any
	v := obj{"id": "/demo/name", "name": "name", "subject": obj{"id": "/demo/name"}}
	mask := obj{"name": true, "subject": obj{"id": true}}
	for _, ids := range []References{Extract(v, mask, nil, nil), Extract(v, nil, mask, nil)} {
		if ids.Named || ids.Alias {
			t.Fatal("masked ownership evidence")
		}
	}
}
