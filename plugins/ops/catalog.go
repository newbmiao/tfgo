// Package ops discovers operational scripts only when the ops command is used.
package ops

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/newbmiao/tfgo/internal/core"
)

const pluginPrefix = "plugin:"

type config struct {
	Allow                  map[string][]string
	Exclude, Examples      []string
	Routes, Python, Search map[string]string
	Catalog                string
	Log                    logConfig
}

type logConfig struct {
	Flags, Skip []string
	Values      map[string][]string
}

type command struct {
	Group string `json:"group"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Sub   string `json:"subdir,omitempty"`
}

func (c command) group() string {
	if c.Group == "_root" {
		return "misc"
	}
	return c.Group
}
func (c command) label() string {
	if c.Group == "_root" {
		return c.Name
	}
	if c.Sub != "" {
		return c.Group + " " + c.Sub + " " + c.Name
	}
	return c.Group + " " + c.Name
}

type catalog struct {
	Version  int       `json:"version"`
	Count    int       `json:"file_count"`
	Modified float64   `json:"max_mtime"`
	Commands []command `json:"commands"`
}

func settings(a *core.App) (config, error) {
	cfg := config{Exclude: []string{"common.py", "lib.sh"}, Catalog: ".cache/ops-catalog.json"}
	spec, err := core.OpsSchema()
	if err != nil {
		return cfg, err
	}
	err = a.LoadYAML("tf/customize/ops.yaml", spec, &cfg)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if !filepath.IsLocal(cfg.Catalog) || path.Ext(cfg.Catalog) != ".json" {
		return cfg, errors.New("invalid OPS catalogue path")
	}
	for key, p := range cfg.Routes {
		valid := filepath.IsLocal(p) && (path.Ext(p) == ".py" || path.Ext(p) == ".sh")
		if name, ok := strings.CutPrefix(p, pluginPrefix); ok {
			_, valid = a.Commands[name]
		}
		if len(strings.Fields(key)) != 2 || !valid {
			return cfg, fmt.Errorf("invalid OPS route %q", key)
		}
	}
	for _, p := range cfg.Python {
		if !filepath.IsLocal(p) {
			return cfg, errors.New("invalid OPS interpreter path")
		}
	}
	return cfg, nil
}

func discover(a *core.App, cfg config) (catalog, error) {
	cat := catalog{Version: 2, Commands: []command{}}
	type key struct{ group, sub, name string }
	found := map[key]command{}
	err := fs.WalkDir(a.FS(), "scripts", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == "scripts" && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		parts := strings.Split(strings.TrimPrefix(p, "scripts/"), "/")
		if d.IsDir() {
			if p == "scripts/tmp" || len(parts) > 2 || len(parts) == 2 && d.Name() == "cache" {
				return fs.SkipDir
			}
			return nil
		}
		ext := path.Ext(p)
		if !d.Type().IsRegular() || (ext != ".sh" && ext != ".py") || slices.Contains(cfg.Exclude, d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		cat.Count++
		cat.Modified = max(cat.Modified, float64(info.ModTime().UnixNano())/1e9)
		for _, dir := range parts[:len(parts)-1] {
			if allowed, restricted := cfg.Allow[dir]; restricted && !slices.Contains(allowed, d.Name()) {
				return nil
			}
		}
		f, err := a.Regular(p)
		if err != nil {
			return err
		}
		var head [2]byte
		n, _ := f.Read(head[:])
		f.Close()
		if n != 2 || string(head[:]) != "#!" {
			return nil
		}
		c := command{Group: "_root", Name: strings.TrimSuffix(d.Name(), ext), Path: p}
		if len(parts) > 1 {
			c.Group = parts[0]
		}
		if len(parts) == 3 {
			c.Sub = parts[1]
		}
		for _, prefix := range []string{c.Group + "-", strings.ReplaceAll(c.Group, "-", "_") + "-"} {
			if name, ok := strings.CutPrefix(c.Name, prefix); ok && name != "" {
				c.Name = name
				break
			}
		}
		k := key{c.Group, c.Sub, c.Name}
		if old, ok := found[k]; !ok || ext == ".sh" && strings.TrimSuffix(old.Path, ".py") == strings.TrimSuffix(p, ext) {
			found[k] = c
		}
		return nil
	})
	if err != nil {
		return cat, err
	}
	if st, e := a.Lstat("tf/customize/ops.yaml"); e == nil {
		cat.Count++
		cat.Modified = max(cat.Modified, float64(st.ModTime().UnixNano())/1e9)
	}
	for name, p := range cfg.Routes {
		if !strings.HasPrefix(p, pluginPrefix) {
			st, e := a.Lstat(p)
			if e != nil || !st.Mode().IsRegular() {
				continue
			}
			cat.Modified = max(cat.Modified, float64(st.ModTime().UnixNano())/1e9)
		}
		cat.Count++
		parts := strings.Fields(name)
		found[key{parts[0], "", parts[1]}] = command{Group: parts[0], Name: parts[1], Path: p}
	}
	for _, c := range found {
		cat.Commands = append(cat.Commands, c)
	}
	slices.SortFunc(cat.Commands, func(a, b command) int {
		if a.Group != b.Group {
			return strings.Compare(a.Group, b.Group)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return cat, nil
}

func (c catalog) save(a *core.App, p string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err = a.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	if st, e := a.Lstat(p); e == nil && !st.Mode().IsRegular() {
		return errors.New("invalid OPS catalogue file")
	}
	f, err := a.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

func Validate(a *core.App) error { _, err := settings(a); return err }
