package planaudit

import "slices"

// Rank connected blocks within one display scope. The edges always describe
// references, even when a delete-only component needs the opposite order.
func orderGroups(groups []*group) {
	users := map[*group][]*group{}
	var collect func([]*group)
	collect = func(list []*group) {
		for _, g := range list {
			for _, d := range g.Deps {
				users[d] = append(users[d], g)
				g.Related, d.Related = true, true
			}
			collect(g.Children)
		}
	}
	collect(groups)
	if len(users) == 0 {
		return
	}
	var order func([]*group)
	order = func(list []*group) {
		local := map[*group]bool{}
		for _, g := range list {
			local[g] = true
			order(g.Children)
		}
		for _, g := range list {
			if !local[g] || !g.Related {
				continue
			}
			rankComponent(g, local, users)
		}
		// Keep unranked groups in their original positions.
		var sorted []*group
		for _, g := range list {
			if g.Level > 0 {
				sorted = append(sorted, g)
			}
		}
		slices.SortStableFunc(sorted, func(a, b *group) int { return a.Level - b.Level })
		for i, g := range list {
			if g.Level > 0 {
				list[i], sorted = sorted[0], sorted[1:]
			}
		}
	}
	order(groups)
}

func rankComponent(g *group, local map[*group]bool, users map[*group][]*group) {
	component := []*group{g}
	local[g] = false
	valid := true
	action := g.Cards[0].Action
	for i := 0; i < len(component); i++ {
		node := component[i]
		for _, c := range node.Cards {
			if c.Action != action {
				valid = false
			}
		}
		for _, edges := range [][]*group{node.Deps, users[node]} {
			for _, other := range edges {
				if unseen, here := local[other]; !here {
					valid = false
				} else if unseen {
					local[other] = false
					component = append(component, other)
				}
			}
		}
	}
	if valid && (action == "create" || action == "delete") {
		rank(component, users, action == "delete")
	}
}

func rank(nodes []*group, users map[*group][]*group, reverse bool) {
	pending := map[*group]int{}
	var ready []*group
	for _, g := range nodes {
		n := len(g.Deps)
		if reverse {
			n = len(users[g])
		}
		pending[g] = n
		if n == 0 {
			ready = append(ready, g)
		}
	}
	for level := 1; len(ready) > 0; level++ {
		var next []*group
		for _, g := range ready {
			g.Level = level
			edges := users[g]
			if reverse {
				edges = g.Deps
			}
			for _, d := range edges {
				pending[d]--
				if pending[d] == 0 {
					next = append(next, d)
				}
			}
			delete(pending, g)
		}
		ready = next
	}
	if len(pending) > 0 {
		for _, g := range nodes {
			g.Level = 0
		}
	}
}
