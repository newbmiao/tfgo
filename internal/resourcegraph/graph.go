// Package resourcegraph resolves dependencies for Terraform blocks and instances.
package resourcegraph

import (
	"github.com/newbmiao/tfgo/internal/core"
	"regexp"
	"slices"
	"strings"
)

var indexes = regexp.MustCompile(`\[(?:"(?:[^"\\]|\\.)*"|\d+|\*)\]`)

func Block(address string) string { return indexes.ReplaceAllString(address, "") }

type Graph struct {
	key    func(string) string
	edges  map[string]map[string]bool
	owners map[string][]candidate
	refs   map[string][]string
}

func New() *Graph {
	return &Graph{
		key: Block, edges: map[string]map[string]bool{},
		owners: map[string][]candidate{}, refs: map[string][]string{},
	}
}

func NewInstances() *Graph { g := New(); g.key = func(s string) string { return s }; return g }

func (g *Graph) Link(from, to string) {
	from, to = g.key(from), g.key(to)
	if from == to || to == "" {
		return
	}
	if g.edges[from] == nil {
		g.edges[from] = map[string]bool{}
	}
	g.edges[from][to] = true
}

func (g *Graph) Explicit(address, target string) bool {
	return g.edges[g.key(address)][g.key(target)]
}

type candidate struct {
	address      string
	alias, named bool
}

// Repeated instances of the same block count as one block candidate.
type choice struct {
	address string
	tied    bool
}

func (c *choice) add(address string) {
	if c.address != "" && c.address != address {
		c.tied = true
	}
	c.address = address
}

// Prefer explicit inputs, then a unique path name among independent owners.
func (g *Graph) owner(from, id string, node *Node) string {
	var explicit, independent, named choice
	for _, c := range g.owners[id] {
		if g.edges[from][c.address] {
			explicit.add(c.address)
		}
		if c.alias {
			continue
		}
		independent.add(c.address)
		if c.named {
			named.add(c.address)
		}
	}
	for _, match := range []choice{explicit, named, independent} {
		if match.tied {
			node.Ambiguous++
			return ""
		}
		if match.address != "" {
			return match.address
		}
	}
	return ""
}

func (g *Graph) Dependencies(address string) []string {
	return g.dependencies(address, &Node{})
}

func (g *Graph) dependencies(address string, node *Node) []string {
	block := g.key(address)
	var out []string
	for target := range g.edges[block] {
		out = append(out, target)
	}
	for _, ref := range g.refs[block] {
		if target := g.owner(block, ref, node); target != "" && target != block {
			out = append(out, target)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func canonical(id string) string {
	if strings.HasPrefix(strings.ToLower(id), "/subscriptions/") {
		return strings.TrimRight(strings.ToLower(id), "/")
	}
	return id
}

// References holds normalized instance IDs. A projection can hash them before caching.
type References struct {
	ID    string   `json:"id,omitempty"`
	Refs  []string `json:"refs,omitempty"`
	Alias bool     `json:"alias,omitempty"`
	Named bool     `json:"named,omitempty"`
}

func Extract(values, sensitive, unknown any, project func(string) string) References {
	var result References
	if sensitive == true || unknown == true {
		return result
	}
	normalize := func(id string) string {
		id = canonical(id)
		if project != nil {
			return project(id)
		}
		return id
	}
	if id, ok := core.Child(values, "id").(string); ok && id != "" && core.Child(sensitive, "id") != true && core.Child(unknown, "id") != true {
		result.ID = normalize(id)
		if name, ok := core.Child(values, "name").(string); ok && name != "" && core.Child(sensitive, "name") != true && core.Child(unknown, "name") != true {
			path := canonical(id)
			if i := strings.LastIndexByte(path, '/'); i > 0 {
				result.Named = strings.EqualFold(path[i+1:], name)
			}
		}
	}
	var walk func(string, any, any, any)
	walk = func(key string, v, mask, pending any) {
		if mask == true || pending == true {
			return
		}
		switch item := v.(type) {
		case map[string]any:
			for k, val := range item {
				if key == "" && k == "id" {
					continue
				}
				walk(k, val, core.Child(mask, k), core.Child(pending, k))
			}
		case []any:
			for i, val := range item {
				walk(key, val, core.Child(mask, i), core.Child(pending, i))
			}
		case string:
			if item == "" {
				return
			}
			// A nested ID can identify the subject of a binding without creating an edge.
			if key == "id" && result.ID != "" && normalize(item) == result.ID {
				result.Alias = true
			}
			if strings.HasSuffix(key, "_id") || strings.HasSuffix(key, "_ids") || key == "scope" {
				ref := normalize(item)
				result.Alias = result.Alias || ref == result.ID
				result.Refs = append(result.Refs, ref)
			}
		}
	}
	walk("", values, sensitive, unknown)
	slices.Sort(result.Refs)
	result.Refs = slices.Compact(result.Refs)
	return result
}

func (g *Graph) Register(address string, ids References) {
	block := g.key(address)
	if id := ids.ID; id != "" {
		g.owners[id] = append(g.owners[id], candidate{block, ids.Alias, ids.Named})

	}
	if len(ids.Refs) > 0 {
		g.refs[block] = append(g.refs[block], ids.Refs...)
	}
}
