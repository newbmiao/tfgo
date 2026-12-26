package tools

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func (t tools) install(args []string) error {
	mode := "all"
	if len(args) > 1 {
		return errors.New("expected one install mode")
	}
	if len(args) > 0 && args[0] != "" {
		mode = args[0]
	}
	switch mode {
	case "--help", "-h", "help":
		return t.println("tfgo install [all|conftest|hooks]")
	case "hooks":
		if err := t.call("pre-commit", "install", "--hook-type", "pre-commit", "--hook-type", "pre-push", "--hook-type", "commit-msg"); err != nil {
			return err
		}
		return t.call("pre-commit", "install-hooks")
	case "all", "conftest":
	default:
		return errors.New("expected all, hooks or conftest")
	}
	names := []string{"conftest"}
	if mode == "all" {
		names = append(names, "jq", "rg", "pre-commit", "terraform-docs", "tfenv", "tflint")
		if t.ProjectProfile() {
			names = append(names, "fzf", "checkov", "go")
		}
	}

	var missing []string
	for _, name := range names {
		if _, err := exec.LookPath(name); err == nil {
			continue
		}
		switch name {
		case "rg":
			name = "ripgrep"
		case "tflint":
			if err := t.call("brew", "tap", "terraform-linters/tap"); err != nil {
				return err
			}
			name = "terraform-linters/tap/tflint"
		}
		missing = append(missing, name)
	}
	if len(missing) > 0 {
		if err := t.call("brew", append([]string{"install"}, missing...)...); err != nil {
			return err
		}
	}
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("%s still missing after install: %w", name, err)
		}
	}
	if mode == "all" {
		if err := t.setup(); err != nil {
			return err
		}
	}
	for _, name := range names {
		flag := "--version"
		if name == "go" {
			flag = "version"
		}
		c := exec.Command(name, flag)
		c.Dir = t.dir
		if b, err := c.Output(); err == nil && len(b) > 0 {
			line, _, _ := strings.Cut(string(b), "\n")
			if err := t.println(line); err != nil {
				return err
			}
		}
	}
	if mode == "all" {
		return t.println("Hooks: tf install hooks")
	}
	return nil
}

func (t tools) setup() error {
	if b, err := t.ReadFile(".terraform-version"); err == nil {
		v := strings.TrimSpace(string(b))
		if v == "" {
			return errors.New("empty .terraform-version")
		}
		if err := t.call("tfenv", "install", v); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if _, err := t.Stat(".pre-commit-config.yaml"); os.IsNotExist(err) {
		return nil
	}
	cfg := t.config(".tflint.hcl")
	if _, err := os.Stat(cfg); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	policies := filepath.Join(filepath.Dir(cfg), ".tflint.d", "policies")
	if st, err := os.Stat(policies); t.ProjectProfile() && err == nil && st.IsDir() {
		if err := linkPolicies(policies); err != nil {
			return err
		}
	}
	return t.call("tflint", "--init", "--config="+cfg)
}

// Replace stale links atomically, never remove a user's real policy directory.
func linkPolicies(target string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".tflint.d")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	link := filepath.Join(dir, "policies")
	old, err := os.Readlink(link)
	if os.IsNotExist(err) {
		return os.Symlink(target, link)
	}
	if err != nil {
		return fmt.Errorf("preserving existing policies path: %w", err)
	}
	if old == target {
		return nil
	}
	tmp, err := os.MkdirTemp(dir, ".link-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // Temporary symlink staging directory.
	next := filepath.Join(tmp, "policies")
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	return os.Rename(next, link)
}
