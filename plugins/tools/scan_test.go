package tools

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/testutil"
)

func TestCheckov(t *testing.T) {
	x, put, trace := fixture(t)
	put("tf/customize/.checkov.yaml", "")
	put("tf/checkov-entrypoint.py", "")
	put("bin/docker", `#!/bin/sh
printf '%s\n' "$*" >> "$TRACE"
case "$*" in *"--directory /tf/base") exit 7;; esac
exit "$INFRA_EXIT"
`)
	t.Setenv("INFRA_EXIT", "0")
	var out strings.Builder
	err := Run(x.App, "check", nil, &out)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("lost first failure: %v", err)
	}
	calls := strings.Split(strings.TrimSpace(trace()), "\n")
	if len(calls) != 2 {
		t.Fatal(calls)
	}
	for i, dir := range []string{"base", "infra"} {
		if !strings.HasSuffix(calls[i], "/tf/tf/checkov-entrypoint.py --config-file /tf/tf/customize/.checkov.yaml --directory /tf/"+dir) ||
			!strings.Contains(out.String(), "Running Checkov on "+dir+"/...") {
			t.Fatalf("%s: %s", calls[i], out.String())
		}
	}
	t.Setenv("INFRA_EXIT", "8")
	err = Run(x.App, "check", nil, &out)
	if !errors.As(err, &exit) || exit.ExitCode() != 8 || !strings.Contains(err.Error(), "base: exit status 7") || !strings.Contains(err.Error(), "infra: exit status 8") {
		t.Fatalf("expected both failures with the last exit code, got %v", err)
	}
}

func TestScanPaths(t *testing.T) {
	x, put, trace := fixture(t)
	put("bin/docker", `#!/bin/sh
printf '<%s>\n' "$@" >> "$TRACE"
case "$*" in *tfsec*) exit 9;; esac
`)
	put("base/with space/main.tf", "")
	t.Chdir(x.dir)
	external := t.TempDir()
	testutil.Must(t, os.Symlink(external, "alias"))
	resolved, err := filepath.EvalSymlinks(external)
	testutil.Must(t, err)
	for _, path := range []string{".", "base/with space", "alias"} {
		testutil.Must(t, x.scan("checkov", []string{path}))
	}
	var exit *exec.ExitError
	if err := x.scan("tfsec", []string{"alias"}); !errors.As(err, &exit) || exit.ExitCode() != 9 {
		t.Fatalf("tfsec status: %v", err)
	}
	log := trace()
	if strings.Contains(log, "--entrypoint") || strings.Contains(log, "--config-file") {
		t.Fatal(log)
	}
	for _, want := range []string{"<bridgecrew/checkov>", "<--directory>\n</tf>", "</tf/base/with space>", "<" + resolved + ":/scan:ro>", "<--directory>\n</scan>", "<" + resolved + ":/src>\n<tfsec/tfsec>\n</src>\n<--soft-fail>"} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in %s", want, log)
		}
	}
}

func TestScanRejectsBadInputBeforeDocker(t *testing.T) {
	x, put, _ := fixture(t)
	put("bin/docker", "#!/bin/sh\necho called >> \"$TRACE\"\n")
	t.Chdir(x.dir)
	for _, args := range [][]string{{"missing"}, {".terraform-version"}, {".", "extra"}} {
		if x.scan("checkov", args) == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if _, err := os.Stat("trace"); !os.IsNotExist(err) {
		t.Fatal("unexpected docker invocation")
	}
}
