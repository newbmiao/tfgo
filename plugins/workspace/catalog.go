package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
)

type Unit struct{ Layer, Stack, Env string }

func (u Unit) Key() string {
	if u.Env != "" {
		return u.Stack + ":" + u.Env
	}
	return u.Stack
}
func (u Unit) Path() string { return filepath.Join(u.Layer, u.Stack) }
func (u Unit) Config() string {
	if u.Env != "" {
		return filepath.Join(u.Path(), "config", u.Env)
	}
	return u.Path()
}
func (u Unit) Backend() string  { return filepath.Join(u.Config(), "backend.hcl") }
func (u Unit) VarsFile() string { return filepath.Join(u.Config(), "terraform.auto.tfvars") }
func (u Unit) Label() string    { return u.Layer + "." + strings.ReplaceAll(u.Key(), ":", ".") }

var slug = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_-]*$")

func dirs(a *core.App, path string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(a.Name(), path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, d := range entries {
		if d.IsDir() && slug.MatchString(d.Name()) && d.Name() != "modules" {
			names = append(names, d.Name())
		}
	}
	return names, nil
}
func exists(path string) bool { st, err := os.Stat(path); return err == nil && st.Mode().IsRegular() }

func Discover(a *core.App, layer string) ([]Unit, error) {
	stacks, err := dirs(a, layer)
	if err != nil {
		return nil, err
	}
	var list []Unit
	for _, s := range stacks {
		u := Unit{layer, s, ""}
		if layer == "base" {
			files, _ := filepath.Glob(filepath.Join(a.Name(), u.Path(), "*.tf"))
			if len(files) > 0 || exists(filepath.Join(a.Name(), u.Backend())) {
				list = append(list, u)
			}
			continue
		}
		envs, err := dirs(a, filepath.Join(u.Path(), "config"))
		if err != nil {
			return nil, err
		}
		for _, e := range envs {
			u.Env = e
			if exists(filepath.Join(a.Name(), u.VarsFile())) || (!a.Workspace.RequireVars && exists(filepath.Join(a.Name(), u.Backend()))) {
				list = append(list, u)
			}
		}
	}
	rank := func(u Unit) int {
		if layer == "base" && u.Stack == a.Workspace.DefaultStack {
			return -1
		}
		if i := slices.Index(a.Workspace.EnvironmentOrder, u.Env); i >= 0 {
			return i
		}
		return len(a.Workspace.EnvironmentOrder)
	}
	slices.SortStableFunc(list, func(x, y Unit) int {
		if layer == "infra" && x.Stack != y.Stack {
			return strings.Compare(x.Stack, y.Stack)
		}
		return rank(x) - rank(y)
	})
	return list, nil
}

func terraformVersion(root string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "terraform", "version", "-json")
	c.Dir = root
	c.Env = append(c.Environ(), "CHECKPOINT_DISABLE=1", "TFENV_AUTO_INSTALL=false")
	data, err := c.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return "not found on PATH"
	}
	var result struct {
		Version string `json:"terraform_version"`
	}
	if err != nil || json.Unmarshal(data, &result) != nil || result.Version == "" {
		return "unavailable (check terraform version in the project directory)"
	}
	return result.Version
}

func Config(a *core.App, args []string, out io.Writer) error {
	for _, v := range args {
		switch v {
		case "-g", "--generate", "generate", "-v", "--verbose":
		case "-h", "--help", "help":
			_, err := fmt.Fprintln(out, "tfgo conf [-g] [-v]")
			return err
		default:
			return errors.New("unknown conf option")
		}
	}
	if _, err := fmt.Fprintf(out, "Project     %s\nTerraform   %s\n\n", a.Name(), terraformVersion(a.Name())); err != nil {
		return err
	}
	for _, layer := range []string{"base", "infra"} {
		list, err := Discover(a, layer)
		if err != nil {
			return err
		}
		var keys, names []string
		for _, u := range list {
			keys = append(keys, u.Key())
			if (layer != "base" || u.Stack != a.Workspace.DefaultStack) && !slices.Contains(names, u.Stack) {
				names = append(names, u.Stack)
			}
		}
		separator := ""
		if layer == "base" {
			separator = "\n"
		}
		if _, err := fmt.Fprintf(out, "%s\n  stacks  %s\n  units   %s\n  targets  -t (local blocks, state on demand; batch modules only)\n%s", layer, strings.Join(names, " "), strings.Join(keys, " "), separator); err != nil {
			return err
		}
	}
	return nil
}

func csv(s string) []string {
	var list []string
	for v := range strings.SplitSeq(s, ",") {
		v = strings.TrimSpace(v)
		if v != "" && !slices.Contains(list, v) {
			list = append(list, v)
		}
	}
	return list
}

type Request struct {
	Units                           []Unit
	Op                              string
	Args                            []string
	Batch, Menu, Target, PickOutput bool
	saved                           string // Resolved per unit for an explicit saved apply.
}

func (r Request) planning() bool { return r.Op == "plan" || r.Op == "apply" }

func selectUnits(all []Unit, stacks, envs string) ([]Unit, error) {
	var selected []Unit
	names := csv(envs)
	if envs == "" {
		names = []string{""}
	}
	for _, s := range csv(stacks) {
		for _, e := range names {
			i := slices.IndexFunc(all, func(u Unit) bool { return u.Stack == s && u.Env == e })
			if i < 0 {
				return nil, errors.New("unknown workspace or environment")
			}
			selected = append(selected, all[i])
		}
	}
	if len(selected) == 0 {
		return nil, errors.New("empty workspace selection")
	}
	return selected, nil
}

func group(r *Request) error {
	var groups, flags []string
	for i := 0; i < len(r.Args); i++ {
		v := r.Args[i]
		if v == "--group" {
			i++
			if i >= len(r.Args) {
				return errors.New("--group requires a value")
			}
			v = "--group=" + r.Args[i]
		}
		if after, ok := strings.CutPrefix(v, "--group="); ok {
			values := csv(after)
			if len(values) == 0 {
				return errors.New("empty group")
			}
			groups = append(groups, values...)
		} else {
			flags = append(flags, v)
		}
	}
	if len(groups) > 0 {
		r.Units = slices.DeleteFunc(r.Units, func(u Unit) bool { return !slices.Contains(groups, u.Stack) && !slices.Contains(groups, u.Env) })
	}
	if len(r.Units) == 0 {
		return errors.New("no matching units")
	}
	r.Args = flags
	return nil
}
