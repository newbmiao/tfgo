package tools

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const scanUsage = "tfgo check|checkov|tfsec [directory]"

func (t tools) scan(name string, args []string) error {
	if len(args) > 1 {
		return errors.New(scanUsage)
	}
	root, err := filepath.EvalSymlinks(t.Name())
	if err != nil {
		return err
	}
	target := root
	explicit := len(args) == 1 && args[0] != ""
	if explicit {
		switch args[0] {
		case "help", "--help", "-h":
			return t.println(scanUsage)
		}
		target, err = filepath.Abs(args[0])
		if err != nil {
			return err
		}
		target, err = filepath.EvalSymlinks(target)
		if err != nil {
			return err
		}
		info, err := os.Stat(target)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("expected a scan directory: %s", args[0])
		}
	}
	if name == "tfsec" {
		if _, err := fmt.Fprintf(t.out, "Running tfsec on %s...\n", target); err != nil {
			return err
		}
		err = t.call("docker", "run", "--rm", "-v", target+":/src", "tfsec/tfsec", "/src", "--soft-fail")
	} else {
		err = t.checkov(root, target, explicit)
	}
	if err != nil {
		return fmt.Errorf("scan failed: %w", err)
	}
	return t.println("Scan completed successfully!")
}

func (t tools) checkov(root, target string, explicit bool) error {
	mounts := []string{"-v", root + ":/tf"}
	dirs := []string{"/tf/base", "/tf/infra"}
	if explicit {
		if rel, err := filepath.Rel(root, target); err == nil && filepath.IsLocal(rel) {
			dirs = []string{path.Join("/tf", filepath.ToSlash(rel))}
		} else {
			mounts = append(mounts, "-v", target+":/scan:ro")
			dirs = []string{"/scan"}
		}
	}
	cfg, err := filepath.Rel(t.Name(), t.config(".checkov.yaml"))
	if err != nil {
		return err
	}
	argv := append([]string{"run", "--rm", "--tty", "-w", "/tf"}, mounts...)
	if _, err := t.Stat("tf/checkov-entrypoint.py"); err == nil {
		argv = append(argv, "--entrypoint", "python", "bridgecrew/checkov", "/tf/tf/checkov-entrypoint.py")
	} else if os.IsNotExist(err) {
		argv = append(argv, "bridgecrew/checkov")
	} else {
		return err
	}
	if _, err := t.Stat(cfg); err == nil {
		argv = append(argv, "--config-file", "/tf/"+filepath.ToSlash(cfg))
	} else if !os.IsNotExist(err) {
		return err
	}
	argv = append(argv, "--directory")
	// A separate process per layer prevents results leaking between scans.
	var failed error
	for _, dir := range dirs {
		label := strings.TrimPrefix(dir, "/tf/")
		switch dir {
		case "/tf":
			label = "."
		case "/scan":
			label = target
		}
		if _, err := fmt.Fprintf(t.out, "Running Checkov on %s/...\n", label); err != nil {
			return errors.Join(failed, err)
		}
		if err := t.call("docker", append(argv, dir)...); err != nil {
			// ExitCode uses the first matching ExitError. Preserve the last failed layer’s status.
			failed = errors.Join(fmt.Errorf("%s: %w", label, err), failed)
		}
	}
	return failed
}
