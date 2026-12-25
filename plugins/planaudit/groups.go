package planaudit

import (
	"fmt"
	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/resourcegraph"
	"slices"
	"strings"
)

type group struct {
	Title    string
	Block    string
	Cards    []card
	Children []*group
	Deps     []*group
	Level    int
	Related  bool
	Key      int
	byTitle  map[string]*group
}

// Use the prior name for a deletion.
func (c *card) identify(d diff) {
	value := d.After
	if value == nil {
		value = d.Before
		d.Unknown = nil
	}
	name := core.FieldPath{"name"}.UniqueString(value, core.LookupOptions{BeforeSensitive: d.OldMask, AfterSensitive: d.NewMask, Unknown: d.Unknown})
	if strings.Contains(c.Address, "[*]") && label.MatchString(name) {
		c.Name = name
	}
}

// Keep each resource block in its module, independent of its dependencies.
func groupCards(cards []card) []*group {
	root := &group{}
	nextKey := 0
	branch := func(g *group, key, title string) *group {
		if child := g.byTitle[key]; child != nil {
			return child
		}
		if g.byTitle == nil {
			g.byTitle = make(map[string]*group)
		}
		nextKey++
		child := &group{Title: title, Key: nextKey}
		g.byTitle[key] = child
		g.Children = append(g.Children, child)
		return child
	}
	counts := map[string]int{}
	for i, c := range cards {
		cards[i].Index = i
		counts[c.Address+" "+c.Name]++
	}
	ordinals := map[string]int{}
	for _, c := range cards {
		if key := c.Address + " " + c.Name; counts[key] > 1 {
			ordinals[key]++
			c.Name = strings.TrimSpace(fmt.Sprintf("%s #%d", c.Name, ordinals[key]))
		}
		g := root
		block := resourcegraph.Block(c.Address)
		addr := block
		if strings.HasPrefix(addr, "output.") {
			g = branch(g, "outputs", "Outputs")
			c.Local = strings.TrimPrefix(addr, "output.")
		} else {
			for strings.HasPrefix(addr, "module.") {
				_, rest, _ := strings.Cut(addr, ".")
				name, tail, ok := strings.Cut(rest, ".")
				if !ok {
					break
				}

				g = branch(g, "module."+name, "module."+name)
				addr = tail
			}
			kind, _, _ := strings.Cut(addr, ".")
			if kind == "data" {
				parts := strings.SplitN(addr, ".", 3)
				if len(parts) > 1 {
					kind += "." + parts[1]
				}
			}
			g = branch(g, "block:"+block, kind)
			g.Block = block
			c.Local = strings.TrimPrefix(addr, kind+".")
			if i := strings.LastIndex(c.Address, "["); i >= 0 && strings.HasSuffix(c.Address, "]") {
				c.Local += c.Address[i:]
			}

		}
		g.Cards = append(g.Cards, c)
	}
	return root.Children
}

// Show one card per change. Links refer to complete resource blocks.
func bindBlocks(groups []*group, graph *resourcegraph.Graph) []*group {
	blocks := map[string]*group{}
	var index func([]*group)
	index = func(list []*group) {
		counts := map[string]int{}
		for _, g := range list {
			counts[g.Title]++
		}
		for _, g := range list {
			if g.Block != "" {
				blocks[g.Block] = g
				if counts[g.Title] > 1 {
					g.Title += "." + g.Block[strings.LastIndex(g.Block, ".")+1:]
				}
			}
			index(g.Children)
		}
	}
	index(groups)
	for block, g := range blocks {
		for _, addr := range graph.Dependencies(block) {
			if target := blocks[addr]; target != nil {
				g.Deps = append(g.Deps, target)
			}
		}
		slices.SortFunc(g.Deps, func(a, b *group) int { return a.Key - b.Key })
	}
	orderGroups(groups)
	return groups
}
