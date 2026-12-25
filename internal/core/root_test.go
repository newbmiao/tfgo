package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFindRoot(t *testing.T) {
	root := t.TempDir()
	for _, marker := range []string{"tf/customize/config.yaml", "nested/tf/customize/config.yaml"} {
		path := filepath.Join(root, marker)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for sub, want := range map[string]string{"tf": root, "nested/tf/customize": filepath.Join(root, "nested")} {
		t.Chdir(filepath.Join(root, sub))
		got, err := FindRoot()
		if err != nil {
			t.Fatal(err)
		}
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
		for _, sub := range []string{"tf/customize", "nested/src"} {
			if err := os.MkdirAll(filepath.Join(root, sub), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(root, "tf/customize/config.yaml"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(root, "nested/.git")
		var err error
		if worktree {
			err = os.WriteFile(marker, []byte("gitdir: example"), 0600)
		} else {
			err = os.Mkdir(marker, 0700)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Chdir(filepath.Join(root, "nested/src"))
		if _, err := FindRoot(); !errors.Is(err, ErrNoProject) {
			t.Fatalf("nested project inherited parent settings: %v", err)
		}
	}
}
