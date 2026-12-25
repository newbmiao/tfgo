package ops

import (
	"errors"
	"github.com/newbmiao/tfgo/internal/core"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpsDiscovery(t *testing.T) {
	root := t.TempDir()
	put := func(name, data string) {
		t.Helper()
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put("tf/customize/ops.yaml", "allow: {tools: [ok.py]}\nlog:\n  skip: [custom]\n  flags: [--brief]\n  values: {--region: [east]}\nroutes:\n  demo custom: tf/customize/demo.sh\n")
	put("scripts/tools/hidden.py", "#!/usr/bin/env python3\n")
	put("scripts/tools/nested/ok.py", "#!/usr/bin/env python3\n")
	put("scripts/demo/cache/ignore.sh", "#!/bin/bash\n")
	put("scripts/demo/show.py", "#!/usr/bin/env python3\nraise Exception()")
	put("scripts/demo/show.sh", "#!/bin/bash\necho from-shell")
	put("tf/customize/demo.sh", "#!/bin/bash\necho custom")
	t.Setenv("RUN_LOG", "1")
	a, err := core.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var out strings.Builder
	call := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := Run(a, args, strings.NewReader(""), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := call("list", "--refresh"); !strings.Contains(got, "ok.py") || strings.Contains(got, "hidden") || strings.Contains(got, "ignore") || strings.Contains(got, "show.py") {
		t.Fatal(got)
	}
	if call("demo", "custom") != "custom\n" || call("show") != "from-shell\n" {
		t.Fatal("route or shell precedence")
	}
	if got := call("logs", "ops", "custom"); strings.Contains(got, "demo custom") {
		t.Fatal(got)
	}
	call("show", "--region", "east", "--brief", "--region", "unknown")
	if got := call("logs", "ops", "show"); !strings.Contains(got, "--region east --brief --region <redacted>") || strings.Contains(got, "unknown") {
		t.Fatal(got)
	}
	put("scripts/demo/nested/demo-sample.py", `#!/usr/bin/env python3
import sys
assert sys.argv[1:] == ["two words", "", "--token", "private"]
sys.exit(17)
`)
	if !strings.Contains(call("search", "sample"), "tfgo ops demo nested sample") {
		t.Fatal("missing new script")
	}
	var exit *exec.ExitError
	err = Run(a, []string{"demo", "nested", "sample", "two words", "", "--token", "private"}, nil, &out)
	if !errors.As(err, &exit) || exit.ExitCode() != 17 {
		t.Fatalf("unexpected result: %v", err)
	}
	if got := call("logs", "ops", "sample"); !strings.Contains(got, "tfgo ops demo nested sample <redacted>") || strings.Contains(got, "private") || strings.Contains(got, "two words") {
		t.Fatal(got)
	}
	put("scripts/demo/second/sample.sh", "#!/bin/bash\nexit 0")
	if Run(a, []string{"sample"}, nil, &out) == nil {
		t.Fatal("ambiguous command executed")
	}
	a.Commands["report"] = "demo"
	put("tf/customize/ops.yaml", "routes:\n  tools report: plugin:report\n")
	put("tf/tmp/bin/demo", "#!/bin/sh\nprintf '<%s>' \"$@\"\n")
	if got := call("tools", "report", "two words", ""); got != "<report><two words><>" {
		t.Fatal(got)
	}
	delete(a.Commands, "report")
	if Validate(a) == nil {
		t.Fatal("accepted unregistered command")
	}
	put("tf/customize/ops.yaml", "routes: {bad: ../outside.sh}")
	if Validate(a) == nil {
		t.Fatal("invalid route accepted")
	}
}

func TestLogConfig(t *testing.T) {
	args := []string{"--env=blue", "--probe", "--env", "private", "--token", "private"}
	if got := (logConfig{}).safeArgs(args); got != "<redacted>" {
		t.Fatal(got)
	}
	cfg := logConfig{Values: map[string][]string{"--env": {"blue"}, "--token": {"private"}}, Flags: []string{"--probe", "--token"}}
	if got := cfg.safeArgs(args); got != "--env blue --probe --env <redacted>" {
		t.Fatal(got)
	}
}
