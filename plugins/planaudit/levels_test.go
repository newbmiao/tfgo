package planaudit

import (
	"slices"
	"testing"
)

func TestDependencyLevels(t *testing.T) {
	for _, tc := range []struct {
		action string
		order  []string
		levels []int
	}{
		{"create", []string{"domain", "pool", "origin", "route"}, []int{1, 1, 2, 3}},
		{"delete", []string{"route", "origin", "domain", "pool"}, []int{1, 2, 2, 3}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			node := func(name string) *group { return &group{Title: name, Cards: []card{{Action: tc.action}}} }
			route, origin, pool, domain := node("route"), node("origin"), node("pool"), node("domain")
			route.Deps = []*group{domain, pool, origin}
			origin.Deps = []*group{pool}
			children := []*group{route, origin, domain, pool}
			orderGroups([]*group{{Children: children}})
			for i, g := range children {
				if g.Title != tc.order[i] || g.Level != tc.levels[i] || !g.Related {
					t.Fatalf("position %d: %s level %d", i, g.Title, g.Level)
				}
			}
			if !slices.Equal(route.Deps, []*group{domain, pool, origin}) {
				t.Fatal("reference direction changed")
			}
		})
	}
}

func TestAmbiguousLevels(t *testing.T) {
	for _, mode := range []string{"cycle", "mixed", "delete → create", "create → delete", "update", "scope", "mixed instances"} {
		t.Run(mode, func(t *testing.T) {
			a := &group{Cards: []card{{Action: "create"}}}
			b := &group{Cards: []card{{Action: "create"}}, Deps: []*group{a}}
			c := &group{Cards: []card{{Action: "create"}}, Deps: []*group{b}}
			groups := []*group{c, b, a}
			switch mode {
			case "cycle":
				b.Deps = append(b.Deps, c)
			case "mixed":
				b.Cards[0].Action = "delete"
			case "mixed instances":
				b.Cards = append(b.Cards, card{Action: "update"})
			case "scope":
				groups = []*group{a, {Children: []*group{b, c}}}
			default:
				b.Cards[0].Action = mode
			}
			orderGroups(groups)
			for _, g := range []*group{a, b, c} {
				if g.Level != 0 || !g.Related {
					t.Fatal("uncertain order should retain links without numbering")
				}
			}
		})
	}
}
