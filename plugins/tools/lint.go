package tools

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func (t tools) lint(args []string) error {
	if len(args) == 0 {
		data, err := exec.Command("git", "-C", t.dir, "ls-files", "-z", "--", "base/*.tf", "infra/*.tf", "tf/*.tf", "base/*.tfvars", "infra/*.tfvars", "tf/*.tfvars").Output()
		if err != nil {
			return err
		}
		args = strings.Split(string(data), "\x00")
	}
	dirs := map[string]bool{}
	checkOPA := false
	for _, path := range args {
		if strings.Contains(filepath.ToSlash(path), ".tflint.d/") || filepath.Base(path) == ".tflint.hcl" {
			checkOPA = true
			continue
		}
		if !slices.Contains([]string{".tf", ".tfvars", ".hcl"}, filepath.Ext(path)) || strings.HasPrefix(filepath.Base(path), ".") {
			continue
		}
		d := filepath.Dir(path)
		if filepath.Base(filepath.Dir(d)) == "config" {
			d = filepath.Dir(filepath.Dir(d))
		}
		if !filepath.IsLocal(d) {
			return errors.New("lint paths must be checkout-relative")
		}
		dirs[d] = true
	}
	if !checkOPA && len(dirs) == 0 {
		return nil
	}
	cfg := t.config(".tflint.hcl")
	// Serialize init for shared provider caches. Drain logs in directory order.
	limit := 4
	if os.Getenv("TF_DATA_DIR") != "" {
		limit = 1
	}
	type job struct {
		log  bytes.Buffer
		done chan error
	}
	var pending []*job
	var failed []error
	finish := func() {
		j := pending[0]
		pending = pending[1:]
		err := <-j.done
		_, writeErr := j.log.WriteTo(t.out)
		failed = append(failed, err, writeErr)
	}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		if len(pending) == limit {
			finish()
		}
		j := &job{done: make(chan error, 1)}
		pending = append(pending, j)
		unit := tools{t.App, &j.log, filepath.Join(t.Name(), dir)}
		failed = append(failed, t.println("init", dir))
		init := exec.Command("terraform", "init", "-backend=false", "-input=false")
		init.Dir, init.Stderr = unit.dir, unit.out
		if err := init.Run(); err != nil {
			j.done <- fmt.Errorf("init %s: %w", dir, err)
			continue
		}
		go func() { j.done <- unit.lintDir(cfg, dir) }()
	}
	for len(pending) > 0 {
		finish()
	}
	stack := cmp.Or(t.Workspace.LintTestStack, t.Workspace.DefaultStack)
	flags := []string{"--chdir=" + filepath.Join(t.Name(), "base", stack)}
	failed = append(failed, t.println("OPA Rego tests"), t.tflint(cfg, false, true, flags))
	return errors.Join(failed...)
}

func (t tools) varGroups() [][]string {
	var groups [][]string
	if t.ProjectProfile() && len(t.Workspace.EnvironmentOrder) > 0 {
		for _, env := range t.Workspace.EnvironmentOrder {
			path := filepath.Join("config", env, "terraform.auto.tfvars")
			if _, err := os.Stat(filepath.Join(t.dir, path)); err == nil {
				groups = append(groups, []string{"--var-file=" + path})
			}
		}
	} else {
		files, _ := filepath.Glob(filepath.Join(t.dir, "config", "*", "*.auto.tfvars"))
		if len(files) == 0 {
			files, _ = filepath.Glob(filepath.Join(t.dir, "*.auto.tfvars"))
		}
		last := ""
		for _, file := range files {
			rel, _ := filepath.Rel(t.dir, file)
			if dir := filepath.Dir(rel); dir != last {
				groups = append(groups, nil)
				last = dir
			}
			groups[len(groups)-1] = append(groups[len(groups)-1], "--var-file="+rel)
		}
	}
	if len(groups) == 0 {
		return [][]string{nil}
	}
	return groups
}

func (t tools) lintDir(cfg, dir string) error {
	parts := strings.Split(filepath.ToSlash(dir), "/")
	module := len(parts) > 1 && (parts[0] == "base" || parts[0] == "infra") && parts[1] == "modules"
	var failed []error
	for _, flags := range t.varGroups() {
		failed = append(failed, t.println("lint", dir, strings.Join(flags, " ")))
		if !module && t.ProjectProfile() {
			c := exec.Command("terraform", append([]string{"validate"}, flags...)...)
			c.Dir, c.Stdout, c.Stderr = t.dir, t.out, t.out
			if err := c.Run(); err != nil {
				failed = append(failed, fmt.Errorf("validate %s: %w", dir, err))
				continue
			}
		}
		failed = append(failed, t.tflint(cfg, module, false, flags))
	}
	return errors.Join(failed...)
}

func (t tools) appendAdvisoryFlags(args []string, module bool) []string {
	for _, plugin := range t.Advisories.Plugins {
		args = append(args, "--enable-plugin="+plugin)
	}
	args = append(args, "--call-module-type=none", "--force", "--format=compact")
	rules := t.Advisories.Rules
	if module {
		rules = slices.Concat(rules, t.Advisories.ModuleRules)
	}
	for _, rule := range rules {
		args = append(args, "--only="+rule)
	}
	return args
}

func (t tools) tflint(cfg string, module, test bool, flags []string) error {
	var failed []error
	for _, kind := range []string{"policies", "advisories"} {
		path := filepath.Join(filepath.Dir(cfg), ".tflint.d", kind)
		args := []string{"--config=" + cfg}
		if kind == "advisories" {
			if _, err := os.Stat(path); os.IsNotExist(err) {
				continue
			}
			if !test {
				failed = append(failed, t.println("Terraform code quality (advisory)"))
				args = t.appendAdvisoryFlags(args, module)
			}
		}
		c := exec.Command("tflint", append(args, flags...)...)
		c.Dir, c.Stdout, c.Stderr = t.dir, t.out, t.out
		c.Env = append(os.Environ(), "TFLINT_OPA_POLICY_DIR="+path)
		if test {
			c.Env = append(c.Env, "TFLINT_OPA_TEST=1")
		}
		if err := c.Run(); err != nil {
			failed = append(failed, fmt.Errorf("tflint %s: %w", kind, err))
		}
	}
	return errors.Join(failed...)
}
