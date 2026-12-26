package planaudit

import (
	"encoding/json"
	"github.com/newbmiao/tfgo/internal/core"
	"reflect"
	"slices"
	"strings"
)

type expression struct{ References []string }

// Nested blocks are arrays. Only direct expressions can supply scalar ID hints.
func (e *expression) UnmarshalJSON(data []byte) error {
	if data[0] == '[' {
		var nested []map[string]expression
		if err := json.Unmarshal(data, &nested); err != nil {
			return err
		}
		for _, block := range nested {
			for _, expr := range block {
				e.References = append(e.References, expr.References...)
			}
		}
		return nil
	}
	if data[0] != '{' {
		return nil
	}
	type direct expression
	return json.Unmarshal(data, (*direct)(e))
}

type resourceConfig struct {
	Address     string
	DependsOn   []string `json:"depends_on"`
	Expressions map[string]expression
	Count       expression `json:"count_expression"`
	Each        expression `json:"for_each_expression"`
}

// Resolve only a single known target. Never infer a name from a private index.
func (data *Document) hints() func(string, *card) {
	names := map[string]string{}
	for _, r := range data.Resources {
		d := r.Change
		if d.NewMask == true || d.OldMask == true || core.Child(d.NewMask, "name") == true || core.Child(d.OldMask, "name") == true || core.Child(d.Unknown, "name") == true || core.Child(d.Unknown, "id") != true {
			continue
		}
		if name, ok := core.Child(d.After, "name").(string); ok && label.MatchString(name) {
			names[r.Address] = name
		}
	}
	configs := map[string]resourceConfig{}
	for _, r := range data.Configuration.Root.Resources {
		configs[r.Address] = r
	}
	return func(addr string, c *card) {
		base, suffix, _ := strings.Cut(addr, "[")
		cfg, ok := configs[base]
		if !ok {
			return
		}
		for i, f := range c.Fields {
			if f.After != "Known after apply" {
				continue
			}
			key := strings.TrimSuffix(f.Name, "[0]")
			if !strings.HasSuffix(key, "_id") && !strings.HasSuffix(key, "_ids") {
				continue
			}
			if key != f.Name && slices.ContainsFunc(c.Fields, func(other field) bool { return other.Name != f.Name && strings.HasPrefix(other.Name, key+"[") }) {
				continue
			}
			target := cfg.idTarget(key, suffix)
			if name := names[target]; name != "" {
				c.Fields[i].After = name + " (ID known after apply)"
			}
		}
	}
}

func (cfg resourceConfig) idTarget(key, index string) string {
	refs := cfg.Expressions[key].References
	if slices.Contains(refs, "each.value.id") {
		refs = cfg.Each.References
	} else if !slices.Contains(refs, "each.key") {
		index = ""
	}
	var target string
	for _, ref := range refs {
		if ref == "each.key" {
			continue
		}
		ref = strings.TrimSuffix(ref, ".id")
		if index != "" && !strings.Contains(ref, "[") {
			ref += "[" + index
		}
		if target != "" && ref != target {
			return ""
		}
		target = ref
	}
	return target
}

func masked(v any) bool {
	switch x := v.(type) {
	case []any:
		return slices.ContainsFunc(x, masked)
	case map[string]any:
		for _, value := range x {
			if masked(value) {
				return true
			}
		}
		return false
	default:
		return x != nil && x != false
	}
}

// Compare configured lists by content, preserving duplicate counts.
func (lists comparisons) compare(path string, d diff) (field, bool) {
	if len(lists) == 0 {
		return field{}, false
	}
	cmp, ok := lists[path[strings.LastIndex(path, ".")+1:]]
	if !ok || masked(d.OldMask) || masked(d.NewMask) || masked(d.Unknown) || reflect.DeepEqual(d.Before, d.After) {
		return field{}, false
	}
	delta := map[string]int{}
	for i, side := range []any{d.Before, d.After} {
		list, ok := side.([]any)
		if !ok {
			return field{}, false
		}
		for _, v := range list {
			parts := []string{}
			for _, key := range cmp.Fields {
				s, ok := core.Child(v, key).(string)
				if !ok || len(s) > 128 {
					return field{}, false
				}
				parts = append(parts, s)
			}
			delta[strings.Join(parts, " · ")] += 2*i - 1
		}
	}
	var removed, added []string
	for v, n := range delta {
		for ; n < 0; n++ {
			removed = append(removed, v)
		}
		for ; n > 0; n-- {
			added = append(added, v)
		}
	}
	slices.Sort(removed)
	slices.Sort(added)
	if len(removed)+len(added) == 0 {
		added = []string{"Order changed only"}
	}
	return field{path, strings.Join(removed, "\n"), strings.Join(added, "\n")}, true
}
