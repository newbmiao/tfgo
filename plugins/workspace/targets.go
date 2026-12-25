package workspace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/ui"
)

var targetBlock = regexp.MustCompile(`(?m)^\s*(?:module\s+"([\w-]+)"|resource\s+"([\w-]+)"\s+"([\w-]+)")\s*\{`)

func (r *Request) targets(a *core.App, errOut io.Writer) error {
	if !r.Target {
		return nil
	}
	if r.Op != "plan" && r.Op != "apply" {
		return errors.New("targets require plan or apply")
	}
	if len(r.Units) == 0 {
		return errors.New("no workspaces selected")
	}
	target, err := r.pickTarget(a, errOut)
	if err != nil {
		return err
	}
	r.Args = append(r.Args, "-target="+target)
	return nil
}

func (r *Request) pickTarget(a *core.App, errOut io.Writer) (string, error) {
	op := strings.ToUpper(r.Op[:1]) + r.Op[1:]
	if r.Batch {
		_, stop := ui.Loading(errOut)
		choices, scope, err := batchTargets(a, r.Units)
		stop()
		if err != nil {
			return "", err
		}
		target, err := ui.Pick(a.UI, op+" · Select module", choices)
		if err == nil {
			r.Units = scope[target]
		}
		return target, err
	}
	u := r.Units[0]
	var names []string
	if a.Workspace.TargetSource == "local" {
		_, stop := ui.Loading(errOut)
		var err error
		names, err = localTargets(a, u, false)
		stop()
		if err != nil {
			return "", err
		}
	}
	return ui.PickTarget(a.UI, op, names, func(block string) ([]string, error) { return stateTargets(a, u, r.Op, block, errOut) })
}

func stateTargets(a *core.App, u Unit, op, block string, errOut io.Writer) ([]string, error) {
	errOut, stop := ui.Loading(errOut)
	defer stop()
	fmt.Fprintf(errOut, "Loading %s targets for %s…\n", op, u.Label())
	var state strings.Builder
	req := Request{Units: []Unit{u}, Op: "state", Args: []string{"list"}}
	if block != "" {
		req.Args = append(req.Args, block)
	}
	if err := execute(a, req, strings.NewReader(""), &state, errOut); err != nil {
		return nil, err
	}
	var addresses []string
	for line := range strings.Lines(state.String()) {
		address := strings.TrimSpace(line)
		if address != "" && !strings.HasPrefix(address, "data.") {
			addresses = append(addresses, address)
		}
	}
	if len(addresses) == 0 {
		return nil, errors.New("no matching instances in state")
	}
	return addresses, nil
}

func batchTargets(a *core.App, selected []Unit) ([]string, map[string][]Unit, error) {
	var choices []string
	scope := map[string][]Unit{}
	byStack := map[string][]string{}
	for _, u := range selected {
		names, ok := byStack[u.Path()]
		if !ok {
			var err error
			names, err = localTargets(a, u, true)
			if err != nil {
				return nil, nil, err
			}
			byStack[u.Path()] = names
		}
		for _, name := range names {
			if len(scope[name]) == 0 {
				choices = append(choices, name)
			}
			if !slices.Contains(scope[name], u) {
				scope[name] = append(scope[name], u)
			}
		}
	}
	return choices, scope, nil
}

func localTargets(a *core.App, u Unit, modulesOnly bool) ([]string, error) {
	var names []string
	files, err := filepath.Glob(filepath.Join(a.Name(), u.Path(), "*.tf"))
	if err != nil {
		return nil, err
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		for _, m := range targetBlock.FindAllSubmatch(b, -1) {
			if m[1] != nil {
				names = append(names, "module."+string(m[1]))
			} else if !modulesOnly {
				names = append(names, string(m[2])+"."+string(m[3]))
			}
		}
	}
	return names, nil
}
