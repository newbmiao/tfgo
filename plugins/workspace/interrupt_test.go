//go:build unix

package workspace

import (
	"bytes"
	"github.com/newbmiao/tfgo/internal/testutil"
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

func cleanupProcessGroup(t *testing.T, group int) {
	t.Helper()
	if err := syscall.Kill(group, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		t.Errorf("clean up process group: %v", err)
	}
}

// Run the wrapper and fake provider in their own terminal-like process group.
func TestBatchInterrupt(t *testing.T) {
	if root := os.Getenv("TFGO_INTERRUPT_FIXTURE"); root != "" {
		a, err := core.Open(root)
		testutil.Must(t, err)
		a.RunLog.Enabled = true
		r := Request{Op: "apply", Batch: true, Units: []Unit{{"base", "one", ""}, {"base", "two", ""}}}
		err = execute(a, r, os.Stdin, os.Stdout, os.Stderr)
		testutil.Must(t, a.Close())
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
			testutil.Write(t, filepath.Join(root, "terraform"), stub, 0700)
			c := exec.Command(os.Args[0], "-test.run=^TestBatchInterrupt$")
			c.Dir = root
			c.Env = []string{"PATH=" + root, "HOME=" + root, "TFGO_INTERRUPT_FIXTURE=" + root}
			c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			var output bytes.Buffer
			c.Stdout, c.Stderr = &output, &output
			testutil.Must(t, c.Start())
			group := -c.Process.Pid
			defer cleanupProcessGroup(t, group)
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
			testutil.Must(t, syscall.Kill(group, syscall.SIGINT))
			waitFor("stopping")
			select {
			case err := <-exited:
				t.Fatalf("wrapper exited during cleanup: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			if mode == "force" {
				testutil.Must(t, syscall.Kill(group, syscall.SIGINT))
			} else {
				testutil.Write(t, filepath.Join(root, "release"), "", 0600)
			}
			select {
			case err := <-exited:
				if err == nil {
					t.Fatal("interrupted wrapper returned success")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("wrapper did not exit")
			}
			if c.ProcessState.ExitCode() != 130 || !strings.Contains(output.String(), "Cancelling") || exists(filepath.Join(root, "done")) != (mode == "graceful") {
				t.Fatalf("exit %v: %s", c.ProcessState, output.String())
			}
			calls := testutil.Read(t, filepath.Join(root, "calls"))
			if strings.Count(calls, "\n") != 2 || strings.Contains(calls, "base/two") {
				t.Fatalf("unexpected calls %s", calls)
			}
			files, _ := filepath.Glob(filepath.Join(root, runlog.Folder, "*.jsonl"))
			if len(files) != 1 {
				t.Fatalf("logs: %v", files)
			}
			data := testutil.Read(t, files[0])
			if strings.Count(data, "\n") != 1 || !strings.Contains(data, `"outcome":"CANCELLED"`) {
				t.Fatalf("unexpected log %s", data)
			}
		})
	}
}
