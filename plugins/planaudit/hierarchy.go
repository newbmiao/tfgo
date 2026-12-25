package planaudit

import (
	"slices"
	"strings"

	"github.com/newbmiao/tfgo/internal/resourcegraph"
)

// Keep the block view when any instance in a connected set lacks a clear
// position. An indexed resource can have several independent dependency trees.
func hierarchy(cards []card, graph, instances *resourcegraph.Graph) []*group {
	addresses := make([]string, len(cards))
	for i, c := range cards {
		addresses[i] = c.address()
	}
	nodes := instances.Hierarchy(addresses)
	for i, node := range nodes {
		cards[i].Ambiguous = node.Ambiguous
	}
	groups := bindBlocks(groupCards(cards), graph)
	buckets := map[int][]int{}
	for i, node := range nodes {
		if node.Root < 0 {
			return groups
		}
		buckets[node.Root] = append(buckets[node.Root], i)
	}
	// Retain the original view when block dependencies cannot be resolved
	// to instances. Never present a block reference as an instance link.
	var covered func([]*group) bool
	covered = func(list []*group) bool {
		for _, g := range list {
			if !covered(g.Children) {
				return false
			}
			for _, c := range g.Cards {
				for _, dep := range g.Deps {
					if !slices.ContainsFunc(nodes[c.Index].Inputs, func(j int) bool { return resourcegraph.Block(cards[j].Address) == dep.Block }) {
						return false
					}
				}
			}
		}
		return true
	}
	if len(buckets) == len(cards) || !covered(groups) {
		return groups
	}
	var filter func([]*group) []*group
	nextKey := 0
	filter = func(list []*group) []*group {
		kept := list[:0]
		for _, g := range list {
			nextKey = max(nextKey, g.Key)
			g.Children = filter(g.Children)
			g.Cards = slices.DeleteFunc(g.Cards, func(c card) bool { return len(buckets[nodes[c.Index].Root]) > 1 })
			if len(g.Cards)+len(g.Children) > 0 {
				kept = append(kept, g)
			}
		}
		return kept
	}
	rest := filter(groups)
	var result []*group
	for i, c := range cards {
		if len(buckets[i]) < 2 {
			continue
		}
		members := buckets[i]

		nextKey++
		title := c.Name
		if title == "" {
			title = c.address()
		}
		g := &group{Key: nextKey, Title: title}
		prefix := c.Kind
		for _, n := range members {
			for prefix != "" && !strings.HasPrefix(cards[n].Kind, prefix) {
				prefix = prefix[:len(prefix)-1]
			}
		}
		prefix = prefix[:strings.LastIndex(prefix, "_")+1]
		var visit func(int)
		visit = func(n int) {
			row := cards[n]
			row.Local = row.Address
			row.Role = strings.ReplaceAll(strings.TrimPrefix(row.Kind, prefix), "_", " ")
			if row.Role == "" {
				row.Role = row.Kind
			}
			row.Depth = min(nodes[n].Depth, 6)
			for _, j := range nodes[n].Inputs {
				row.Links = append(row.Links, link{Index: j, Address: cards[j].address()})
			}
			g.Cards = append(g.Cards, row)
			for _, child := range nodes[n].Children {
				visit(child)
			}
		}
		visit(i)
		result = append(result, g)
	}
	return append(result, rest...)
}

type link struct {
	Index   int
	Address string
}

func (c card) address() string {
	if c.InstanceAddress != "" {
		return c.InstanceAddress
	}
	return c.Address
}
