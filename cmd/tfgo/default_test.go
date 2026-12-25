package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultProject(t *testing.T) {
	f := setup(t)
	t.Setenv("HOME", f.root)
	t.Chdir(f.root)
	f.put("one project/"+config, "schemaVersion: 1\n")
	f.put("two/"+config, "schemaVersion: 1\n")
	f.put("two/.git", "gitdir: example")
	f.put("broken/"+config, "schemaVersion: 2\n")
	f.put("unrelated/.git", "gitdir: example")
	one := filepath.Join(f.root, "one project")
	two := filepath.Join(f.root, "two")
	call := func(want string, args ...string) {
		t.Helper()
		var out strings.Builder
		err := run(args, strings.NewReader(""), &out)
		if want == "" {
			if err == nil {
				t.Fatalf("expected error for %q", args)
			}
		} else if err != nil || strings.TrimSpace(out.String()) != want {
			t.Fatalf("%q: %q, %v", args, out.String(), err)
		}
	}
	call("", "root")
	call(one, "use", "one project")
	saved := f.read(".tfgo/config.yaml")
	if !strings.HasPrefix(saved, "defaultRoot: ") || strings.Count(saved, "\n") != 1 {
		t.Fatal(saved)
	}
	call(one, "root")
	call(two, "--root", "two", "root")
	call("", "--root", "missing", "root")
	call("", "use", "broken")
	call("", "use", "unrelated")
	call("", "use", "missing")
	if f.read(".tfgo/config.yaml") != saved {
		t.Fatal("changed default")
	}
	t.Chdir(filepath.Join(two, "tf"))
	call(two, "root")
	call(one, "--root", "~/one project", "root")
	t.Chdir(filepath.Join(f.root, "unrelated"))
	call("", "root")
	t.Chdir(f.root)
	call(two, "use", "~/two")
	call(two, "root")
	if err := os.Remove(filepath.Join(two, config)); err != nil {
		t.Fatal(err)
	}
	call("", "root")
	f.put(".tfgo/config.yaml", "defaultRoot: ~/one project\n")
	call(one, "root")
	f.put(".tfgo/config.yaml", "defaultRoot: ~/one project\nterraform: {}\n")
	call("", "root")
	call(one, "--root", one, "root")
	call("Default project cleared", "use", "--unset")
	call("Default project cleared", "use", "--unset")
	call("", "root")
}

func TestConfigReportsResolvedVersion(t *testing.T) {
	f := setup(t)
	f.put(config, "schemaVersion: 1\n")
	f.put(".terraform-version", "latest\n")
	f.put("bin/terraform", `#!/bin/sh
[ "$*" = "version -json" ] && [ "$TFENV_AUTO_INSTALL" = false ] && [ -f .terraform-version ] || exit 1
echo '{"terraform_version":"1.9.7"}'
`)
	bin := filepath.Join(f.root, "bin")
	if err := os.Chmod(filepath.Join(bin, "terraform"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Chdir(t.TempDir())
	got := f.call("", "conf")
	if !strings.Contains(got, f.root) || !strings.Contains(got, "1.9.7") {
		t.Fatal(got)
	}
	t.Setenv("PATH", t.TempDir())
	if got := f.call("", "conf"); !strings.Contains(got, "not found on PATH") {
		t.Fatal(got)
	}
}
