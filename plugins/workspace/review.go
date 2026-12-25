package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/planaudit"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
		workspace := ""
		if len(args) == 3 && args[1] == "--workspace" {
			workspace = args[2]
		} else if len(args) != 1 {
			return errors.New("expected --workspace base/STACK or infra/STACK/ENV")
		}
		if workspace == "" {
			name := filepath.Base(plan)
			if m := nativePlan.FindStringSubmatch(name); m != nil {
				workspace = strings.TrimSuffix(strings.Join(m[1:], "/"), "/")
			} else if m := namedPlan.FindStringSubmatch(name); m != nil {
				workspace = m[1] + "/" + m[2]
				if m[1] == "infra" {
					if i := strings.LastIndex(workspace, "-"); i > 0 {
						workspace = workspace[:i] + "/" + workspace[i+1:]
					}
				}
			} else {
				cwd, _ := os.Getwd()
				rel, _ := filepath.Rel(a.Name(), cwd)
				parts := strings.Split(filepath.ToSlash(rel), "/")
				if len(parts) > 1 && parts[0] == "base" {
					workspace = "base/" + parts[1]
				}
				if len(parts) >= 4 && parts[0] == "infra" && parts[2] == "config" {
					workspace = "infra/" + parts[1] + "/" + parts[3]
				}
			}
		}
		p := strings.Split(workspace, "/")
		if !(len(p) == 2 && p[0] == "base" || len(p) == 3 && p[0] == "infra") {
			return errors.New("specify --workspace base/STACK or infra/STACK/ENV")
		}
		for _, part := range p {
			if !slug.MatchString(part) || part == "all" {
				return errors.New("invalid workspace")
			}
		}
		var buf bytes.Buffer
		if err = Run(a, append(p, "show", "-json", plan), in, &buf, os.Stderr); err != nil {
			return err
		}
		in = &buf
		title = workspace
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
	fmt.Fprintln(out, path)
	return nil
}
