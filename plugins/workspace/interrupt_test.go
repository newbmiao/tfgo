//go:build unix

package workspace

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/runlog"
)

// Run the wrapper and fake provider in their own terminal-like process group.
func TestBatchInterrupt(t *testing.T) {
	if root := os.Getenv("TFGO_INTERRUPT_FIXTURE"); root != "" {
		a, err := core.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		a.RunLog.Enabled = true
		r := Request{Op: "apply", Batch: true, Units: []Unit{{"base", "one", ""}, {"base", "two", ""}}}
		err = execute(a, r, os.Stdin, os.Stdout, os.Stderr)
		a.Close()
		os.Exit(ExitCode(err))
	}
	for _, mode := range []string{"graceful", "force"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			stub := `#!/bin/sh
echo "$1 $2" >>calls
[ "$2" = init ] && exit 0
[ "$2" = plan ] || exit 3
trap 'echo stopping >stopping; while [ ! -f release ]; do /bin/sleep 0.02; done; echo done >done; exit 1' INT
echo ready >ready
while :; do /bin/sleep 0.02; done
`
			if err := os.WriteFile(filepath.Join(root, "terraform"), []byte(stub), 0700); err != nil {
				t.Fatal(err)
			}
			c := exec.Command(os.Args[0], "-test.run=^TestBatchInterrupt$")
			c.Dir = root
			c.Env = []string{"PATH=" + root, "HOME=" + root, "TFGO_INTERRUPT_FIXTURE=" + root}
			c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			var output bytes.Buffer
			c.Stdout, c.Stderr = &output, &output
			if err := c.Start(); err != nil {
				t.Fatal(err)
			}
			group := -c.Process.Pid
			defer syscall.Kill(group, syscall.SIGKILL)
			exited := make(chan error, 1)
			go func() { exited <- c.Wait() }()
			waitFor := func(name string) {
				t.Helper()
				timeout := time.After(6 * time.Second)
				for !exists(filepath.Join(root, name)) {
					select {
					case err := <-exited:
						t.Fatalf("early exit %v: %s", err, output.String())
					case <-timeout:
						t.Fatalf("timeout waiting for %s", name)
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			waitFor("ready")
			if err := syscall.Kill(group, syscall.SIGINT); err != nil {
				t.Fatal(err)
			}
			waitFor("stopping")
			select {
			case <-exited:
				t.Fatal("wrapper exited during cleanup")
			case <-time.After(100 * time.Millisecond):
			}
			if mode == "force" {
				if err := syscall.Kill(group, syscall.SIGINT); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(root, "release"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				t.Fatal("wrapper did not exit")
			}
			if c.ProcessState.ExitCode() != 130 || !strings.Contains(output.String(), "Cancelling") || exists(filepath.Join(root, "done")) != (mode == "graceful") {
				t.Fatalf("exit %v: %s", c.ProcessState, output.String())
			}
			calls, _ := os.ReadFile(filepath.Join(root, "calls"))
			if strings.Count(string(calls), "\n") != 2 || strings.Contains(string(calls), "base/two") {
				t.Fatalf("unexpected calls %s", calls)
			}
			files, _ := filepath.Glob(filepath.Join(root, runlog.Folder, "*.jsonl"))
			if len(files) != 1 {
				t.Fatalf("logs: %v", files)
			}
			data, _ := os.ReadFile(files[0])
			if bytes.Count(data, []byte("\n")) != 1 || !bytes.Contains(data, []byte(`"outcome":"CANCELLED"`)) {
				t.Fatalf("unexpected log %s", data)
			}
		})
	}
}
