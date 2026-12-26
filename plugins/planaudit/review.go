package planaudit

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/resourcegraph"
	"github.com/newbmiao/tfgo/internal/web"
)

func ID() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(rand.Text())))[:12] }

type field struct{ Name, Before, After string }
type card struct {
	Depth                                         int
	Ambiguous                                     int
	Links                                         []link
	Action, Address, Name, Local, InstanceAddress string
	Kind, Role                                    string
	Index                                         int
	Fields, Preview, Computed                     []field
}
type reportData struct {
	ID, Title string
	Notice    string
	Groups    []*group
	Counts    *Counts
}

//go:embed web/index.html
var reviewHTML string

var reportPage = template.Must(template.New("plan").Parse(web.Layout(reviewHTML)))

// Restrict the format of short labels used in headings.
var label = regexp.MustCompile(`^[[:alnum:]_. -]{1,128}$`)

func display(value any) string {
	switch v := value.(type) {
	case nil:
		return "—"
	case []any:
		return fmt.Sprintf("%d items", len(v))
	case map[string]any:
		return fmt.Sprintf("%d fields", len(v))
	default:
		return fmt.Sprint(v)
	}
}

func unpack(v any) any {
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if (strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")) && json.Unmarshal([]byte(s), &v) == nil {
			return v
		}
	}
	return v
}

// Descend only when both sides can share one kind of path.
func childPaths(a, b, unknown any) (map[string]bool, int) {
	keys := map[string]bool{}
	n := 0

	for _, v := range []any{a, b, unknown} {
		switch m := v.(type) {
		case map[string]any:
			for k := range m {
				keys[k] = true
			}
		case []any:
			n = max(n, len(m))
		case nil, bool:
		default:
			return nil, 0
		}
	}
	if len(keys) > 0 && n > 0 {
		return nil, 0
	}
	return keys, n
}

func (d diff) card(addr string, cmp comparisons) card {
	c := card{Action: strings.Join(d.Actions, " → "), Address: addr}
	var walk func(string, diff, int)
	walk = func(path string, x diff, depth int) {
		hide := x.OldMask == true || x.NewMask == true
		if depth < 64 && !hide && x.Unknown != true {
			if row, ok := cmp.compare(path, x); ok {
				c.Preview = append(c.Preview, row)
			}
			a, b := unpack(x.Before), unpack(x.After)
			keys, n := childPaths(a, b, x.Unknown)
			if len(keys) > 0 || n > 0 {
				start := len(c.Fields)
				visit := func(k any, p string) {
					walk(p, diff{Before: core.Child(a, k), After: core.Child(b, k), OldMask: core.Child(x.OldMask, k), NewMask: core.Child(x.NewMask, k), Unknown: core.Child(x.Unknown, k)}, depth+1)
				}
				for k := range keys {
					visit(k, strings.TrimPrefix(path+"."+k, "."))
				}
				for i := range n {
					visit(i, fmt.Sprintf("%s[%d]", path, i))
				}
				if len(c.Fields) > start || reflect.DeepEqual(a, b) {
					return
				}
			}
		}
		if reflect.DeepEqual(x.Before, x.After) && x.Unknown != true && (x.OldMask == true) == (x.NewMask == true) {
			return
		}
		if path == "" {
			path = "value"
		}
		f := field{path, display(x.Before), display(x.After)}
		if x.Unknown == true {
			f.After = "Known after apply"
		}
		if masked(x.OldMask) || masked(x.NewMask) {
			f.Before, f.After = "Sensitive", "Sensitive"
		}
		c.Fields = append(c.Fields, f)
	}
	walk("", d, 0)
	slices.SortFunc(c.Fields, func(a, b field) int { return strings.Compare(a.Name, b.Name) })
	return c
}

func (data *Document) render(w io.Writer, id, title string, changes *Changes) error {
	report := reportData{ID: id, Title: title}
	if changes == nil {
		if analyzed, _, err := data.Analyze(); err == nil {
			changes = &analyzed
		}
	}
	if changes != nil {
		counts := changes.Counts()
		report.Counts = &counts
	}
	if data.Errored {
		report.Notice = "Terraform reported an error. This plan may be partial."
	} else if data.Complete != nil && !*data.Complete {
		report.Notice = "Terraform marked this plan incomplete."
	}
	report.Groups = data.reviewGroups()
	return reportPage.Execute(w, report)
}

func (data *Document) reviewGroups() []*group {
	var cards []card
	hint := data.hints()
	graph := data.Configuration.Root.graph()
	instances := resourcegraph.NewInstances()
	for _, r := range data.Resources {
		values, mask, unknown := r.Change.After, r.Change.NewMask, r.Change.Unknown
		if values == nil {
			values, mask, unknown = r.Change.Before, r.Change.OldMask, nil
		}
		ids := resourcegraph.Extract(values, mask, unknown, nil)
		graph.Register(r.Address, ids)
		instances.Register(r.Address, ids)
		// Unchanged resources can still connect two changed resources.
		if !r.Change.changed() {
			continue
		}
		c := r.Change.card(core.Address(r.Address), data.comparisons[r.Type])
		c.Kind = r.Type
		hint(r.Address, &c)
		if r.Address != c.Address {
			c.InstanceAddress = r.Address
		}
		if c.Action == "create" {
			c.splitComputed()
		}
		c.identify(r.Change)
		cards = append(cards, c)
	}
	for name, d := range data.Outputs {
		if d.changed() {
			cards = append(cards, d.card("output."+name, nil))
		}
	}
	slices.SortStableFunc(cards, func(a, b card) int { return strings.Compare(a.Address, b.Address) })
	return hierarchy(cards, graph, instances)
}

// Keep computed fields visible when they are the only details of a create.
func (c *card) splitComputed() {
	fields := c.Fields[:0]
	for _, f := range c.Fields {
		if f.Before == "—" && f.After == "Known after apply" {
			c.Computed = append(c.Computed, f)
		} else {
			fields = append(fields, f)
		}
	}
	c.Fields = fields
	if len(fields) == 0 {
		c.Fields, c.Computed = c.Computed, nil
	}
}

func Review(r io.Reader, path, id, title string) error {
	data, err := Decode(r)
	if err != nil {
		return err
	}
	return data.Save(path, id, title)
}

func (data *Document) Save(path, id, title string) error {
	return data.SaveReviewed(path, id, title, nil)
}

// SaveReviewed reuses the change set validated before applying a saved plan.
func (data *Document) SaveReviewed(path, id, title string, changes *Changes) error {
	return core.WriteAtomic(path, func(w io.Writer) error {
		return data.render(w, id, title, changes)
	})
}
