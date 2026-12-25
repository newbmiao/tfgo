package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/shlex"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/ui"
)

var operations = strings.Fields("init validate fmt plan apply output show state import refresh console providers version workspace test graph force-unlock taint untaint destroy")

var shortcuts = map[string]string{
	"menu": "", "--menu": "", "-t": "",
	"-p": "plan", "-pt": "plan", "-a": "apply", "-at": "apply",
	"-v": "validate", "-o": "output", "-oj": "output",
}

func menuRequested(args []string) bool {
	if len(args) == 0 {
		return true
	}
	_, ok := shortcuts[args[0]]
	return ok
}

func Layer(a *core.App, args []string) (string, []string, error) {
	if len(args) > 0 {
		switch args[0] {
		case "b", "base":
			return "base", args[1:], nil
		case "i", "infra":
			return "infra", args[1:], nil
		}
	}
	cwd, _ := os.Getwd()
	rel, _ := filepath.Rel(a.Name(), cwd)
	layer, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	if layer == "base" || layer == "infra" {
		return layer, args, nil
	}
	if menuRequested(args) {
		layer, err := ui.Pick(a.UI, "workspace", []string{"base", "infra"})
		return layer, args, err
	}
	return "", nil, errors.New("unknown command (see tfgo help)")
}

func Parse(a *core.App, args []string) (Request, error) {
	var r Request
	layer, args, err := Layer(a, args)
	if err != nil {
		return r, err
	}
	all, err := Discover(a, layer)
	if err != nil {
		return r, err
	}
	if len(all) == 0 {
		return r, errors.New("no workspaces discovered")
	}
	switch {
	case menuRequested(args):
		choices := []string{}
		for _, u := range all {
			choices = append(choices, u.Key())
		}
		key, err := ui.Pick(a.UI, layer, choices)
		if err != nil {
			return r, err
		}
		for _, u := range all {
			if u.Key() == key {
				r.Units = []Unit{u}
			}
		}
	case args[0] == "all":
		r.Units, r.Batch, args = all, true, args[1:]
	case layer == "base":
		s := a.Workspace.DefaultStack
		if !slices.Contains(operations, args[0]) || slices.ContainsFunc(all, func(u Unit) bool { return u.Stack == args[0] }) {
			s, args = args[0], args[1:]
		}
		if s == "" {
			if len(all) != 1 {
				return r, errors.New("specify a base stack or set workspace.defaultStack")
			}
			s = all[0].Stack
		}
		r.Batch = strings.Contains(s, ",")
		r.Units, err = selectUnits(all, s, "")
	default:
		if len(args) < 2 {
			return r, errors.New("expected stack and environment")
		}
		r.Batch = strings.Contains(args[0]+args[1], ",")
		r.Units, err = selectUnits(all, args[0], args[1])
		args = args[2:]
	}
	if err != nil {
		return r, err
	}
	if menuRequested(args) {
		if err = r.menu(a, args); err != nil {
			return r, err
		}
	} else {
		r.Op, r.Args = args[0], args[1:]
	}
	if !slices.Contains(operations, r.Op) {
		return r, errors.New("unknown Terraform operation")
	}
	if r.Batch {
		err = group(&r)
	}
	return r, err
}

func (r *Request) parseMenu(a *core.App, args []string) error {
	r.Menu = true
	if len(args) > 0 && (args[0] == "menu" || args[0] == "--menu") {
		args = args[1:]
	}
	if len(args) > 0 {
		flag := args[0]
		op, ok := shortcuts[flag]
		if !ok {
			return errors.New("unknown menu shortcut")
		}
		r.Op = op
		r.Target = flag == "-t" || flag == "-pt" || flag == "-at"
		args = args[1:]
		if (flag == "-p" || flag == "-a") && len(args) > 0 && args[0] == "-t" {
			r.Target = true
			args = args[1:]
		}
		if flag == "-oj" {
			r.Args = []string{"-json"}
		}
	}
	if r.Op == "" {
		r.Op = a.Workspace.InteractiveDefault
		if val := os.Getenv("TF_FEATURE_INTERACTIVE_DEFAULT"); val != "" {
			r.Op = val
		}
		if r.Op != "plan" && r.Op != "apply" {
			return errors.New("invalid interactive default")
		}
	}
	if len(args) > 0 {
		if r.Op != "output" || len(args) != 1 || strings.HasPrefix(args[0], "-") {
			return errors.New("unexpected menu arguments")
		}
		r.Args = append(r.Args, args[0])
	}
	return nil
}

func (r *Request) menu(a *core.App, args []string) error {
	if err := r.parseMenu(a, args); err != nil {
		return err
	}
	if r.Op == "plan" || r.Op == "apply" {
		choices := []string{"-refresh=false", "-refresh-only", "-refresh=false -parallelism=1", "-parallelism=1", "none"}
		if r.Op == "plan" {
			choices[1] += " -detailed-exitcode"
			choices = append(choices, "-refresh=false -lock=false")
		}
		if !a.PlanAudit.SaveJSON {
			choices = append(choices, "-refresh=false --save-plan")
		}
		const custom = "Custom flags…"
		flags, err := ui.Pick(a.UI, r.flagsTitle(), append(choices, custom))
		if err != nil {
			return err
		}
		if flags == custom {
			r.Args, err = ui.Input(a.UI, r.flagsTitle(), "-refresh=false -parallelism=4", customFlags)
			return err
		}
		if flags != "none" {
			r.Args = strings.Fields(flags)
		}
	}
	return nil
}

func (r Request) flagsTitle() string {
	if len(r.Units) == 1 {
		return r.Units[0].Label() + " · " + r.Op + " flags"
	}
	// Keep the operation and count visible even when the terminal clips long lists.
	var groups []string
	for i, u := range r.Units {
		if i > 0 && u.Env != "" && u.Stack == r.Units[i-1].Stack {
			groups[len(groups)-1] += "," + u.Env
		} else {
			groups = append(groups, u.Key())
		}
	}
	return fmt.Sprintf("%s flags · %d workspaces · %s", r.Op, len(r.Units), strings.Join(groups, "  "))
}

func customFlags(line string) ([]string, error) {
	args, err := shlex.Split(line)
	if err != nil {
		return nil, errors.New("Check for unmatched quotes or a trailing backslash.")
	}
	if len(args) == 0 {
		return nil, errors.New("Enter a flag or press Esc to cancel.")
	}
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") || strings.Trim(arg, "-") == "" {
			return nil, errors.New("Flags must start with '-'. Try -parallelism=4.")
		}
	}
	return args, nil
}
