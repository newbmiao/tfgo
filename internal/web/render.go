// Package web shares inline assets and private snapshot output across page plugins.
package web

import (
	"crypto/rand"
	_ "embed"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/newbmiao/tfgo/internal/core"
)

//go:embed assets/theme.css
var theme string

//go:embed assets/storage.js
var storage string

func Layout(source string) string {
	return strings.NewReplacer("<style>", "<style>\n"+theme+"\n", "/* page-state */", storage).Replace(source)
}

type Page func(io.Writer, bool) error

const DashboardDir = core.RuntimeDir + "/dashboard/"

func Snapshot(a *core.App, name string, render Page) (string, error) {
	if err := a.Prepare("dashboard"); err != nil {
		return "", err
	}
	dest := DashboardDir + name
	tmp := dest + "." + rand.Text()
	f, err := a.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer a.Remove(tmp) //nolint:errcheck // Already gone after a successful rename.
	if err := errors.Join(render(f, false), f.Close()); err != nil {
		return "", err
	}
	if err = a.Rename(tmp, dest); err != nil {
		return "", err
	}
	return filepath.Join(a.Name(), dest), nil
}
