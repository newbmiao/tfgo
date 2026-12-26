package core_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/testutil"
)

func TestFindRoot(t *testing.T) {
	root := t.TempDir()
	for _, marker := range []string{"tf/customize/config.yaml", "nested/tf/customize/config.yaml"} {
		testutil.Write(t, filepath.Join(root, marker), "", 0600)
	}
	for sub, want := range map[string]string{"tf": root, "nested/tf/customize": filepath.Join(root, "nested")} {
		t.Chdir(filepath.Join(root, sub))
		got, err := core.FindRoot()
		testutil.Must(t, err)
		actual, err := os.Stat(got)
		expected, _ := os.Stat(want)
		if err != nil || !os.SameFile(actual, expected) {
			t.Fatalf("from %s: got %q, want %q", sub, got, want)
		}
	}
}

func TestFindRootStopsAtNestedCheckout(t *testing.T) {
	for _, worktree := range []bool{false, true} {
		root := t.TempDir()
		testutil.Write(t, filepath.Join(root, "tf/customize/config.yaml"), "", 0600)
		marker := filepath.Join(root, "nested/.git")
		if worktree {
			testutil.Write(t, marker, "gitdir: example", 0600)
		} else {
			testutil.Must(t, os.MkdirAll(marker, 0700))
		}
		src := filepath.Join(root, "nested", "src")
		testutil.Must(t, os.Mkdir(src, 0700))
		t.Chdir(src)
		if _, err := core.FindRoot(); !errors.Is(err, core.ErrNoProject) {
			t.Fatalf("nested project inherited parent settings: %v", err)
		}
	}
}
