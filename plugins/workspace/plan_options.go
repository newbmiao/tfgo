package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Check user-supplied flags before adding trusted workspace paths.
func (x *execution) prepareFlags(r *Request) error {
	if err := x.checkFlags(r); err != nil {
		return err
	}
	project := x.app.ProjectProfile()
	if x.app.Workspace.RequireVars && x.u.Env != "" && !exists(filepath.Join(x.app.Name(), x.u.VarsFile())) {
		return errors.New("missing environment tfvars")
	}
	if err := r.resolvePlan(x.app.Name()); err != nil || r.saved != "" {
		return err
	}
	if r.Op == "refresh" && project && x.u.Env == "" {
		r.Args = append([]string{"-compact-warnings"}, r.Args...)
	}
	if !r.needsVars(project, x.u.Env) {
		return nil
	}
	files, err := filepath.Glob(filepath.Join(x.app.Name(), x.u.Config(), "*.auto.tfvars"))
	if err != nil {
		return err
	}
	for i, path := range files {
		if !project {
			path, err = filepath.Rel(x.dir, path)
			if err != nil {
				return err
			}
		}
		files[i] = "-var-file=" + path
	}
	r.Args = append(files, r.Args...)
	return nil
}

func (r Request) needsVars(project bool, env string) bool {
	if !project {
		return r.planning() || r.Op == "validate"
	}
	return env != "" && (r.planning() || slices.Contains([]string{"refresh", "console", "import"}, r.Op))
}

func sharedValueFlag(key string) bool {
	return key == "-parallelism" || key == "-lock-timeout"
}

// A fixed path cannot identify a different plan for each selected workspace.
func checkPlanScope(args []string) error {
	for i := 0; i < len(args); i++ {
		key, _, inline := splitFlag(args[i])
		if key == "-out" || key == "--save-plan" && inline || !strings.HasPrefix(args[i], "-") {
			return errPlanScope
		}
		if inline || i+1 == len(args) {
			continue
		}
		takesValue := sharedValueFlag(key) || slices.Contains([]string{"-target", "-replace", "-var", "-var-file", "-exclude", "-invoke"}, key)
		next := args[i+1]
		if takesValue && !strings.HasPrefix(next, "-") && !savedPlanArg(next) {
			i++
		}
	}
	return nil
}

func savedPlanArg(v string) bool {
	return !strings.HasPrefix(v, "-") && strings.HasSuffix(v, ".tfplan")
}

// Resolve both supported relative paths before changing the working directory.
func (r *Request) resolvePlan(root string) error {
	op, flags := r.Op, r.Args
	if op != "apply" && op != "show" {
		return nil
	}
	i := slices.IndexFunc(flags, savedPlanArg)
	if i < 0 {
		return nil
	}
	path := flags[i]
	if !filepath.IsAbs(path) {
		project := filepath.Join(root, path)
		local, err := os.Stat(path)
		if err != nil || !local.Mode().IsRegular() {
			path = project
		} else if other, err := os.Stat(project); err == nil && !os.SameFile(local, other) {
			return errors.New("ambiguous saved plan path; specify an absolute path")
		}
	}
	absolute, err := filepath.Abs(path)
	if err != nil || !exists(absolute) {
		return errors.New("saved plan not found")
	}
	if slices.ContainsFunc(flags[i+1:], savedPlanArg) {
		return errors.New("multiple saved plans")
	}
	r.Args = slices.Clone(flags)
	if op == "apply" {
		r.saved = absolute
		r.Args = slices.Delete(r.Args, i, i+1)
	} else {
		r.Args[i] = absolute
	}
	return nil
}

type planOptions struct {
	plan, apply           []string
	output                string
	export, detailed, raw bool
}

// Route options before init. A saved plan accepts only execution flags.
func (o *planOptions) parse(r Request, dir string) error {
	flags := r.Args
	for len(flags) > 0 {
		key, value, inline := splitFlag(flags[0])
		shared := sharedValueFlag(key)
		n := 1
		if !inline && (shared || key == "-out") {
			if len(flags) < 2 || r.saved != "" && strings.HasPrefix(flags[1], "-") {
				return fmt.Errorf("missing %s value", key)
			}
			n, value = 2, flags[1]
		}
		args := flags[:n]
		flags = flags[n:]
		switch {
		case shared || key == "-no-color":
			o.apply = append(o.apply, args...)
		case key == "-json":
			o.raw = true
			if inline && r.Op == "apply" {
				var err error
				o.raw, err = strconv.ParseBool(value)
				if err != nil {
					return errors.New("invalid -json value")
				}
			}
		case r.saved != "":
			if key != "-input" && key != "-lock" && key != "-compact-warnings" {
				return errors.New("saved plans have fixed scope; remove unsupported options or create a new plan")
			}
			o.apply = append(o.apply, args...)
			continue
		case key == "-detailed-exitcode" && !inline:
			o.detailed = true
			continue
		case key == "-auto-approve" && r.Op == "apply":
			continue
		case key == "--save-plan" || key == "-out":
			if err := o.setOutput(r.Op, dir, key, value, inline); err != nil {
				return err
			}
			continue
		}
		o.plan = append(o.plan, args...)
	}
	if o.export && o.detailed {
		return errors.New("cannot combine --save-plan and -detailed-exitcode")
	}
	return nil
}

func (o *planOptions) setOutput(op, dir, key, value string, inline bool) error {
	if o.export || o.output != "" || key == "-out" && op != "plan" {
		return errors.New("conflicting plan outputs")
	}
	o.export = key == "--save-plan"
	if !inline && o.export {
		return nil
	}
	if value == "" {
		return errors.New("empty plan path")
	}
	if !o.export && !filepath.IsAbs(value) {
		value = filepath.Join(dir, value)
	}
	var err error
	o.output, err = filepath.Abs(value)
	return err
}
