package planaudit

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/resourcegraph"
	"github.com/newbmiao/tfgo/internal/web"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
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

type diff struct {
	Actions       []string
	Before, After any
	OldMask       any `json:"before_sensitive"`
	NewMask       any `json:"after_sensitive"`
	Unknown       any `json:"after_unknown"`
}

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

func (d diff) card(addr string, cmp comparisons) card {
	c := card{Action: strings.Join(d.Actions, " → "), Address: addr}
	var walk func(string, string, diff, int)
	walk = func(path, name string, x diff, depth int) {
		hide := x.OldMask == true || x.NewMask == true
		if depth < 64 && !hide && x.Unknown != true {
			if row, ok := cmp.compare(path, x); ok {
				c.Preview = append(c.Preview, row)
			}
			a, b := unpack(x.Before), unpack(x.After)
			keys := map[string]bool{}
			n := 0
			scalar := false
			for _, v := range []any{a, b, x.Unknown} {
				switch m := v.(type) {
				case map[string]any:
					for k := range m {
						keys[k] = true
					}
				case []any:
					n = max(n, len(m))
				case nil, bool:
				default:
					scalar = true
				}
			}
			if !scalar && (len(keys) > 0 || n > 0) && !(len(keys) > 0 && n > 0) {
				start := len(c.Fields)
				visit := func(k any, p, key string) {
					walk(p, key, diff{Before: core.Child(a, k), After: core.Child(b, k), OldMask: core.Child(x.OldMask, k), NewMask: core.Child(x.NewMask, k), Unknown: core.Child(x.Unknown, k)}, depth+1)
				}
				for k := range keys {
					visit(k, strings.TrimPrefix(path+"."+k, "."), k)
				}
				for i := range n {
					visit(i, fmt.Sprintf("%s[%d]", path, i), name)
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
	walk("", "", d, 0)
	slices.SortFunc(c.Fields, func(a, b field) int { return strings.Compare(a.Name, b.Name) })
	return c
}

type Document struct {
	comparisons   map[string]comparisons
	Complete      *bool
	Errored       bool
	Configuration struct {
		Root moduleConfig `json:"root_module"`
	} `json:"configuration"`
	Planned   *struct{} `json:"planned_values"`
	Resources []struct {
		Address, Type string
		Change        diff
	} `json:"resource_changes"`
	Outputs map[string]diff `json:"output_changes"`
}

func Decode(r io.Reader) (*Document, error) {
	var data Document
	dec := json.NewDecoder(r)
	if dec.Decode(&data) != nil || dec.Decode(new(any)) != io.EOF || data.Planned == nil {
		return nil, fmt.Errorf("invalid plan document")
	}
	return &data, nil
}

func (data *Document) Analyze() (Changes, bool, error) {
	var changes Changes
	for _, r := range data.Resources {
		var group *[]string
		switch strings.Join(r.Change.Actions, ",") {
		case "create":
			group = &changes.Create
		case "update":
			group = &changes.Update
		case "delete":
			group = &changes.Delete
		case "create,delete", "delete,create":
			group = &changes.Replace
		case "no-op", "read":
			continue
		default:
			return Changes{}, false, fmt.Errorf("unsupported plan action")
		}
		*group = append(*group, core.Address(r.Address))
	}
	changed := changes.Counts() != (Counts{})
	for _, out := range data.Outputs {
		if len(out.Actions) > 0 && out.Actions[0] != "no-op" {
			changed = true
		}
	}
	return changes, changed, nil
}

func (data *Document) render(w io.Writer, id, title string) error {
	report := reportData{ID: id, Title: title}
	if changes, _, err := data.Analyze(); err == nil {
		counts := changes.Counts()
		report.Counts = &counts
	}
	if data.Errored {
		report.Notice = "Terraform reported an error. This plan may be partial."
	} else if data.Complete != nil && !*data.Complete {
		report.Notice = "Terraform marked this plan incomplete."
	}
	var cards []card
	add := func(addr string, d diff, cmp comparisons) *card {
		if len(d.Actions) == 0 || d.Actions[0] == "no-op" {
			return nil
		}
		cards = append(cards, d.card(addr, cmp))
		return &cards[len(cards)-1]
	}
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
		if c := add(core.Address(r.Address), r.Change, data.comparisons[r.Type]); c != nil {
			c.Kind = r.Type
			hint(r.Address, c)
			if r.Address != c.Address {
				c.InstanceAddress = r.Address
			}
			if c.Action == "create" {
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
			c.identify(r.Change)
		}
	}
	for k, v := range data.Outputs {
		add("output."+k, v, nil)
	}
	slices.SortStableFunc(cards, func(a, b card) int { return strings.Compare(a.Address, b.Address) })
	report.Groups = hierarchy(cards, graph, instances)
	return reportPage.Execute(w, report)
}

func Review(r io.Reader, path, id, title string) error {
	data, err := Decode(r)
	if err != nil {
		return err
	}
	return data.Save(path, id, title)
}
func (data *Document) Save(path, id, title string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".review-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = data.render(f, id, title)
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	return os.Rename(f.Name(), path)
}
