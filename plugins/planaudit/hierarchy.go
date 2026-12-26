package planaudit

import (
	"cmp"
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
	if len(buckets) == len(cards) || !covered(groups, cards, nodes) {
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
	for i := range cards {
		if len(buckets[i]) < 2 {
			continue
		}
		members := buckets[i]

		nextKey++
		result = append(result, instanceGroup(nextKey, i, members, cards, nodes))
	}
	return append(result, rest...)
}

// Retain the original view when block dependencies cannot be resolved
// to instances. Never present a block reference as an instance link.
func covered(list []*group, cards []card, nodes []resourcegraph.Node) bool {
	for _, g := range list {
		if !covered(g.Children, cards, nodes) {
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

func instanceGroup(key, i int, members []int, cards []card, nodes []resourcegraph.Node) *group {
	c := cards[i]
	g := &group{Key: key, Title: cmp.Or(c.Name, c.address())}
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
		role := strings.ReplaceAll(strings.TrimPrefix(row.Kind, prefix), "_", " ")
		row.Role = cmp.Or(role, row.Kind)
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
	return g
}

type link struct {
	Index   int
	Address string
}

func (c card) address() string {
	return cmp.Or(c.InstanceAddress, c.Address)
}
