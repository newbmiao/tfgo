// Package tools runs command-specific tools without a command shell.
package tools

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/newbmiao/tfgo/internal/core"
)

type tools struct {
	*core.App
	out io.Writer
	dir string
}

func scanCommand(name string) func(tools, []string) error {
	return func(t tools, args []string) error { return t.scan(name, args) }
}

var handlers = map[string]func(tools, []string) error{
	"install": tools.install,
	"lint":    tools.lint,
	"check":   scanCommand("checkov"),
	"checkov": scanCommand("checkov"),
	"tfsec":   scanCommand("tfsec"),
}

var Names = slices.Sorted(maps.Keys(handlers))

func Run(a *core.App, cmd string, args []string, out io.Writer) error {
	fn, ok := handlers[cmd]
	if !ok {
		return errors.New("unknown tool")
	}
	return fn(tools{a, out, a.Name()}, args)
}

func (t tools) println(args ...any) error {
	_, err := fmt.Fprintln(t.out, args...)
	return err
}

func (t tools) call(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Dir = t.dir
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, t.out, os.Stderr
	return c.Run()
}

func (t tools) config(name string) string {
	local := filepath.Join(t.Name(), "tf", "customize", name)
	if st, e := os.Stat(local); e == nil && st.Mode().IsRegular() {
		return local
	}
	return filepath.Join(t.Name(), "tf", name)
}
