package dashboard

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/newbmiao/tfgo/internal/resourcegraph"
	"github.com/newbmiao/tfgo/internal/web"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/workspace"
)

type object = map[string]any
type instance struct {
	Status, Deposed string
	Index           any `json:"index_key"`
	Attributes      object
	Sensitive       [][]struct{ Value any } `json:"sensitive_attributes"`
	Dependencies    []string
}

type localState struct {
	Version   int
	Resources []struct {
		Mode, Module, Type, Name string
		Instances                []instance
	}
	Outputs map[string]struct {
		Sensitive   bool
		Type, Value any
	}
}

var (
	backendPath = regexp.MustCompile(`(?m)^\s*path\s*=\s*"([^"]+)"`)
	blocked     = regexp.MustCompile(`(?i)password|passwd|connection.string|api.key|shared.key|instrumentation.key|^sas$|(?:^|[_.-])keys?$|^db_user$|-----BEGIN|eyJ[\w-]+\.|token|secret|credential|access.key|private.key|signature|authorization|bearer |saskey|://|/subscriptions/|[a-f0-9]{8}-[a-f0-9]{4}-|\d+\.\d+\.\d+\.\d+`)
	allowed     = regexp.MustCompile(`^[\w .():/-]{1,150}$`)
	index       = regexp.MustCompile(`\[(?:"(?:[^"\\]|\\.)*"|\d+)\]`)
	internal    = regexp.MustCompile(`^(terraform_|random_|time_|null_|local_|tls_|external_)`)
	relation    = regexp.MustCompile(`assignment|_member|_owner|permission|_grant|access_policy|_association|_attachment|_binding|_link$`)
)

func label(v any) string {
	s, _ := v.(string)
	if !allowed.MatchString(s) || blocked.MatchString(s) {
		return ""
	}
	return s
}
func hashed(v string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(v)))[:24] }

func arm(v any) string {
	raw, _ := v.(string)
	s := strings.TrimRight(strings.ToLower(raw), "/")
	if !strings.HasPrefix(s, "/subscriptions/") {
		return ""
	}
	return hashed(s)
}
func segment(v any, key string) string {
	s, _ := v.(string)
	parts := strings.Split(s, "/")
	for i, f := range parts {
		if strings.EqualFold(f, key) && i+1 < len(parts) {
			return label(parts[i+1])
		}
	}
	return ""
}

func (i instance) fields() object {
	for _, attr := range i.Sensitive {
		if len(attr) > 0 {
			if field, ok := attr[0].Value.(string); ok {
				delete(i.Attributes, field)
			}
		}
	}
	return i.Attributes
}

type resourceRule struct {
	Internal                bool
	Label, Segment, Network string
	Name, Target            core.FieldPath
	TypeField               core.FieldPath `yaml:"typeField"`
	Order                   int
}

func links(rule resourceRule, a object) object {
	info := object{}
	if len(rule.Target) > 0 {
		target := rule.Target.UniqueString(a, core.LookupOptions{})
		switch rule.Segment {
		case "":
			info["target"] = label(target)
		case "last":
			scope := target
			parts := strings.Split(strings.TrimRight(scope, "/"), "/")
			if arm(scope) != "" && len(parts) >= 5 && !blocked.MatchString(parts[len(parts)-2]) {
				info["target"] = label(parts[len(parts)-1])
			}
		default:
			info["target"] = segment(target, rule.Segment)
		}
	}
	rid := a["id"]
	switch rule.Network {
	case "association":
		rid = a["network_security_group_id"]
		subnet := a["subnet_id"]
		info["subnet"] = segment(subnet, "subnets")
		info["vnet"] = segment(subnet, "virtualNetworks")
		info["subnetRG"] = segment(subnet, "resourceGroups")
	case "rule":
		for _, k := range []string{"direction", "access", "protocol"} {
			info[k] = label(a[k])
		}
		if p, ok := a["priority"].(float64); ok {
			info["priority"] = p
		}
		ports, _ := a["destination_port_ranges"].([]any)
		if single, _ := a["destination_port_range"].(string); single != "" {
			ports = []any{single}
		}
		var values []string
		for _, v := range ports {
			if s, ok := v.(string); ok && portRange.MatchString(s) {
				values = append(values, s)
			}
		}
		info["ports"] = strings.Join(values, ", ")
	case "group":
	default:
		return info
	}
	info["nsg"] = segment(rid, "networkSecurityGroups")
	info["nsgRG"] = segment(rid, "resourceGroups")
	raw, _ := rid.(string)
	if key := arm(strings.Split(strings.ToLower(raw), "/securityrules/")[0]); key != "" {
		info["link"] = key
	}
	return info
}

func (state localState) snapshot(rules map[string]resourceRule) *snapshot {
	rows := [][]any{}
	regions := map[any]string{}
	blocks := map[string][]int{}
	graph := resourcegraph.New()
	var inputs []input
	for _, r := range state.Resources {
		if r.Mode != "managed" {
			continue
		}
		typ := r.Type
		rule := rules[typ]
		kind := 0
		if rule.Internal || internal.MatchString(typ) {
			kind = 2
		} else if relation.MatchString(typ) {
			kind = 1
		}
		addr := core.Address(strings.TrimPrefix(index.ReplaceAllString(r.Module, "[*]")+"."+typ+"."+r.Name, "."))
		block := resourcegraph.Block(addr)
		for _, inst := range r.Instances {
			if inst.Deposed != "" {
				continue
			}
			attrs := inst.fields()
			info := links(rule, attrs)
			if inst.Index != nil || strings.Contains(addr, "[*]") {
				info["instance"] = hashed(fmt.Sprint(r.Module, typ, r.Name, inst.Index))
			}
			display := ""
			if len(rule.Name) > 0 {
				display = label(rule.Name.UniqueString(attrs, core.LookupOptions{}))
			}
			if display == "" && kind == 0 && !blocked.MatchString(typ) {
				display = label(attrs["name"])
				if display == "" {
					display = label(attrs["display_name"])
				}
			}
			blocks[block] = append(blocks[block], len(rows))
			for _, dep := range inst.Dependencies {
				graph.Link(block, dep)
			}
			inputs = append(inputs, input{References: resourcegraph.Extract(attrs, nil, nil, hashed)})
			kindName, rg, loc := typ, label(attrs["resource_group_name"]), label(attrs["location"])
			if len(rule.TypeField) > 0 {
				raw := rule.TypeField.UniqueString(attrs, core.LookupOptions{})
				if name := label(strings.SplitN(raw, "@", 2)[0]); name != "" {
					kindName = name
				}
				if rg == "" {
					rg = segment(attrs["id"], "resourceGroups")
				}
			}
			if rg == "" {
				rg, _ = info["subnetRG"].(string)
			}
			if rule.Network == "group" && info["link"] != nil {
				regions[info["link"]] = loc
			}
			rows = append(rows, []any{kind, kindName, display, rg, loc, addr, inst.Status == "tainted", info})
		}
	}
	for _, r := range rows {
		if r[4] == "" {
			r[4] = regions[r[7].(object)["link"]]
		}
	}
	// State dependencies identify blocks. Only a singleton target is unambiguous.
	for block, members := range blocks {
		var ids, local []int
		for _, dep := range graph.Dependencies(block) {
			targets := blocks[dep]
			if len(targets) > 0 {
				ids = append(ids, targets[0])
			}
			if len(targets) == 1 {
				local = append(local, targets[0])
			}
		}
		if len(ids) > 0 {
			slices.Sort(ids)
			rows[members[0]][7].(object)["deps"] = ids
			for _, i := range members {
				inputs[i].Local = local
			}
		}
	}
	return &snapshot{Rows: rows, Inputs: inputs}
}

type projections struct {
	Scalars, Maps, Multiline, Fields []string
	Nested                           map[string][]string
	Resources                        map[string]resourceRule `yaml:"-"`
}

var portRange = regexp.MustCompile(`^(?:\*|[0-9]{1,5}(?:-[0-9]{1,5})?)$`)

func (p projections) project(name string, val any) any {
	hidden := false
	var visit func(string, any, int) any
	visit = func(k string, v any, depth int) any {
		if blocked.MatchString(k) || depth > 30 {
			hidden = true
			return nil
		}
		switch data := v.(type) {
		case object:
			out := object{}
			for key, item := range data {
				if label(key) == "" {
					hidden = true
					continue
				}
				if part := visit(key, item, depth+1); part != nil {
					out[key] = part
				}
			}
			if len(out) > 0 || len(data) == 0 {
				return out
			}
		case []any:
			out := []any{}
			for _, item := range data {
				if part := visit(k, item, depth+1); part != nil {
					out = append(out, part)
				}
			}
			if len(out) > 0 || len(data) == 0 {
				return out
			}
		default:
			if depth == 0 && slices.Contains(p.Scalars, name) || depth == 1 && slices.Contains(p.Maps, name) || depth > 0 && slices.Contains(p.Fields, k) || depth == 2 && slices.Contains(p.Nested[name], k) {
				switch v.(type) {
				case bool, float64:
					return v
				case string:
					if text := v.(string); label(v) != "" || depth == 0 && slices.Contains(p.Multiline, name) && len(text) <= 16000 && !blocked.MatchString(text) && !strings.Contains(strings.ToLower(text), "sig=") {
						return v
					}
				}
			}
		}
		hidden = true
		return nil
	}
	result := visit(name, val, 0)
	if result == nil {
		return nil
	}
	return object{"data": result, "partial": hidden}
}
func inventory(a *core.App, u workspace.Unit, p projections) *snapshot {
	folder := u.Config()
	data, err := a.ReadFile(filepath.Join(folder, "backend.hcl"))
	if err != nil {
		return nil
	}
	m := backendPath.FindSubmatch(data)
	if m == nil {
		return nil
	}
	path := filepath.Join(u.Path(), string(m[1]))
	expected := filepath.Join(folder, "terraform.tfstate")
	if path != expected && path != filepath.Join(".tfstate", expected) {
		return nil
	}
	f, err := a.Regular(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	var state localState
	if json.NewDecoder(f).Decode(&state) != nil || state.Version != 4 {
		return nil
	}
	outputs := [][]any{}
	for key, o := range state.Outputs {
		var value any
		if !o.Sensitive {
			value = p.project(key, o.Value)
		}
		typ := o.Type
		if items, ok := typ.([]any); ok && len(items) > 0 {
			typ = items[0]
		}
		outputs = append(outputs, []any{key, label(typ), o.Sensitive, value})
	}
	slices.SortFunc(outputs, func(x, y []any) int { return strings.Compare(x[0].(string), y[0].(string)) })
	record := state.snapshot(p.Resources)
	record.Time = st.ModTime().In(a.Zone).Format("2006-01-02 15:04")
	record.Outputs = outputs
	return record
}

//go:embed web/index.html
var layout string

//go:embed web/style.css
var style string

//go:embed web/app.js
var script string

var page = web.Layout(strings.NewReplacer("/* dashboard-style */", style, "/* dashboard-script */", script).Replace(layout))

// Reuse only the filtered inventory, with identical projection settings.
func previous(a *core.App, version string) inventoryData {
	b, err := a.ReadFile(web.DashboardDir + "index.html")
	if err != nil || !bytes.Contains(b, []byte(`data-projection="`+version+`"`)) {
		return nil
	}
	_, raw, ok := bytes.Cut(b, []byte(`<script id="inventory" type="application/json">`))
	if !ok {
		return nil
	}
	raw, _, _ = bytes.Cut(raw, []byte("</script>"))
	var prior inventoryData
	if json.Unmarshal(raw, &prior) != nil {
		return nil
	}
	for _, stack := range prior {
		for _, record := range stack {
			if record == nil {
				continue
			}
			if len(record.Inputs) != len(record.Rows) {
				return nil
			}
			for i, row := range record.Rows {
				if len(row) != 8 {
					return nil
				}
				if info, _ := row[7].(object); info == nil {
					return nil
				}
				for _, j := range record.Inputs[i].Local {
					if j < 0 || j >= len(record.Rows) {
						return nil
					}
				}
			}
		}
	}
	return prior
}

type Explorer struct {
	mu      sync.Mutex
	version string
	last    inventoryData
}

func (x *Explorer) Render(w io.Writer, a *core.App, events any, days int, live bool) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	data := inventoryData{}
	var states []*snapshot
	var cfg struct {
		Outputs   projections
		Resources map[string]resourceRule
	}
	const file = "tf/customize/dashboard.yaml"
	if b, err := a.ReadFile(file); err == nil {
		if err := core.DecodeSettings(bytes.NewReader(b), &cfg); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	fields := cfg.Outputs
	fields.Resources = cfg.Resources
	for typ, r := range fields.Resources {
		if typ == "" || r.Order < 0 || !slices.Contains([]string{"", "group", "rule", "association"}, r.Network) || (r.Segment != "" && len(r.Target) == 0) {
			return fmt.Errorf("invalid dashboard resource rule for %q", typ)
		}
	}
	display := map[string]object{}
	for typ, r := range fields.Resources {
		if r.Label != "" || r.Order != 0 {
			display[typ] = object{"Label": r.Label, "Order": r.Order}
		}
	}
	labels, _ := json.Marshal(display)
	settings, _ := json.Marshal(fields)
	version := "tfgo-v6-" + hashed(string(settings))
	prior := x.last
	if version != x.version {
		prior = nil
	}
	loaded := prior != nil
	for _, layer := range []string{"base", "infra"} {
		list, err := workspace.Discover(a, layer)
		if err != nil {
			return err
		}
		for _, u := range list {
			k := filepath.ToSlash(u.Path())
			if data[k] == nil {
				data[k] = map[string]*snapshot{}
			}
			env := u.Env
			if env == "" {
				env = "base"
			}
			record := inventory(a, u, fields)
			if record == nil {
				if !loaded {
					prior = previous(a, version)
					loaded = true
				}
				if last := prior[k][env]; last != nil {
					last.Stale = true
					record = last
				}
			}
			data[k][env] = record
			if record != nil {
				states = append(states, record)
			}
		}
	}
	resolve(states)
	x.version, x.last = version, data
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	runs, err := json.Marshal(events)
	if err != nil {
		return err
	}
	link, mode := "", "Snapshot"
	if live {
		link = `<a class="tf-link" href="history.html">Audit history ↗</a>`
		mode = "Live · refresh to update"
	}
	span := fmt.Sprintf("%d days · UTC%s", days, a.Now.Format("-07:00"))
	_, err = strings.NewReplacer("tfgo-v1", version, "RANGE_HERE", span, "HISTORY_LINK", link, "STAMP_HERE", mode+" · "+a.Now.Format("15:04:05"), "RESOURCE_RULES_HERE", string(labels), "DATA_HERE", string(payload), "RUNS_HERE", string(runs)).WriteString(w, page)
	return err
}
