// Package testutil owns shared test fixtures.
package testutil

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newbmiao/tfgo/internal/core"
)

func Open(t testing.TB, root string) *core.App {
	t.Helper()
	a, err := core.Open(root)
	Must(t, err)
	t.Cleanup(func() { Must(t, a.Close()) })
	return a
}

func Write(t testing.TB, path, data string, mode os.FileMode) {
	t.Helper()
	Must(t, os.MkdirAll(filepath.Dir(path), 0700))
	Must(t, os.WriteFile(path, []byte(data), mode))
}

// Must fails at the calling fixture or test step.
func Must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func Read(t testing.TB, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	Must(t, err)
	return string(data)
}

// FailMessage simulates a broken pipe on writes starting with the given prefix.
type FailMessage string

func (prefix FailMessage) Write(p []byte) (int, error) {
	if strings.HasPrefix(string(p), string(prefix)) {
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}
