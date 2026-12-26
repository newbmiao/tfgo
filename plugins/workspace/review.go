package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/planaudit"
)

var namedPlan = regexp.MustCompile(`^(base|infra)-(.+)-[0-9]{8}-[0-9]{6}\.tfplan$`)
var nativePlan = regexp.MustCompile(`^(base|infra)\.([\w-]+)(?:\.([\w-]+))?\.(?:plan|apply)\.\d{8}-\d{6}\.[a-f0-9]{12}\.tfplan$`)

func Review(a *core.App, args []string, in io.Reader, out io.Writer) error {
	var path, title string
	switch {
	case len(args) == 2 && (args[0] == "-o" || args[0] == "--output"):
		path = args[1]
		title = strings.TrimSuffix(filepath.Base(path), ".html")
	case len(args) > 0 && strings.HasSuffix(args[0], ".tfplan"):
		plan, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}
		if !exists(plan) {
			return errors.New("saved plan not found")
		}
		workspace, err := reviewWorkspace(a.Name(), plan, args[1:])
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		if err = Run(a, append(workspace, "show", "-json", plan), in, &buf, os.Stderr); err != nil {
			return err
		}
		in = &buf
		title = strings.Join(workspace, "/")
		path = strings.TrimSuffix(plan, ".tfplan") + ".review.html"
	default:
		return errors.New("review [-o report.html | file.tfplan [--workspace PATH]]")
	}
	if !strings.HasSuffix(path, ".html") {
		return errors.New("expected an HTML output file")
	}
	plan, err := planaudit.Decode(in)
	if err != nil {
		return err
	}
	if err = plan.LoadReviewConfig(a.Root); err != nil {
		return err
	}
	if err := plan.Save(path, planaudit.ID(), title); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, path)
	return err
}

func reviewWorkspace(root, plan string, args []string) ([]string, error) {
	var workspace string
	if len(args) == 2 && args[0] == "--workspace" {
		workspace = args[1]
	} else if len(args) != 0 {
		return nil, errors.New("expected --workspace base/STACK or infra/STACK/ENV")
	}
	if workspace == "" {
		workspace = inferWorkspace(root, filepath.Base(plan))
	}
	parts := strings.Split(workspace, "/")
	base := len(parts) == 2 && parts[0] == "base"
	infra := len(parts) == 3 && parts[0] == "infra"
	if !base && !infra {
		return nil, errors.New("specify --workspace base/STACK or infra/STACK/ENV")
	}
	for _, part := range parts {
		if !slug.MatchString(part) || part == "all" {
			return nil, errors.New("invalid workspace")
		}
	}
	return parts, nil
}

func inferWorkspace(root, name string) string {
	if m := nativePlan.FindStringSubmatch(name); m != nil {
		return strings.TrimSuffix(strings.Join(m[1:], "/"), "/")
	}
	if m := namedPlan.FindStringSubmatch(name); m != nil {
		stack := m[2]
		if i := strings.LastIndex(stack, "-"); m[1] == "infra" && i >= 0 {
			stack = stack[:i] + "/" + stack[i+1:]
		}
		return m[1] + "/" + stack
	}
	cwd, _ := os.Getwd()
	rel, _ := filepath.Rel(root, cwd)
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) > 1 && parts[0] == "base" {
		return "base/" + parts[1]
	}
	if len(parts) >= 4 && parts[0] == "infra" && parts[2] == "config" {
		return "infra/" + parts[1] + "/" + parts[3]
	}
	return ""
}
