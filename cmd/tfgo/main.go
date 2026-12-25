package main

import (
	"errors"
	"fmt"
	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/ops"
	"github.com/newbmiao/tfgo/plugins/runlog"
	"github.com/newbmiao/tfgo/plugins/tools"
	"github.com/newbmiao/tfgo/plugins/workspace"
	"io"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const usage = `tfgo · Terraform workspaces
  tfgo use DIR | use --unset
  tfgo [--root DIR] root
  tfgo ops [list|search QUERY|logs|GROUP COMMAND ...]
  tfgo config-check
  tfgo check|checkov|tfsec [directory]
  tfgo lint [file ...] | install [all|conftest|hooks]
  tfgo b|base [stack|all] COMMAND [flags]
  tfgo i|infra STACK ENV COMMAND [flags]
  tfgo i all COMMAND [--group STACK,ENV]
  tfgo conf [-g] [-v]
  tfgo [b|i] [workspace] [shortcut]
    No shortcut opens the configured plan or apply menu.
    -p plan   -a apply   -v validate   -o [name] output   -oj [name] JSON output
    -oj without a name includes all outputs, including sensitive values in plain text.
    -t target with configured action   -pt plan target   -at apply target
    -p -t and -a -t are equivalent to -pt and -at.
  tfgo review [file.tfplan [--workspace PATH] | -o FILE]
  tfgo [--root DIR] logs [query] [-d N] [-v] [--web | --serve]
  tfgo [--root DIR] dashboard [query] [-d N] [--no-open | --offline | --serve]
Filters: --stack NAME --env ENV --resource TEXT
Dashboard opens the local HTML page by default.`

type view struct {
	APIVersion int
	Days       int
	Web        bool
	NoOpen     bool
	Offline    bool
	Serve      bool
	Verbose    bool
	Filter     runlog.Filter
}

func (v *view) parse(args []string) (string, error) {
	query := ""
	for len(args) > 0 {
		k := args[0]
		args = args[1:]
		switch k {
		case "-v", "--verbose":
			v.Verbose = true
		case "--serve":
			v.Serve, v.Web = true, true
		case "--web":
			v.Web = true
		case "--offline":
			v.Offline = true
		case "--no-open":
			v.NoOpen = true
		case "-d", "--days", "--stack", "--env", "--resource":
			if len(args) == 0 || args[0] == "" {
				return "", fmt.Errorf("missing value for %s", k)
			}
			value := args[0]
			args = args[1:]
			switch k {
			case "--stack":
				v.Filter.Stack = value
			case "--env":
				v.Filter.Environment = value
			case "--resource":
				v.Filter.Resource = value
			default:
				n, err := strconv.Atoi(value)
				if err != nil {
					return "", errors.New("invalid days")
				}
				v.Days = n
			}
		default:
			if strings.HasPrefix(k, "-") || query != "" {
				return "", errors.New("unexpected argument")
			}
			query = k
		}
	}
	return query, nil
}

func reserved(name string) bool {
	return slices.Contains(tools.Names, name) || slices.Contains(strings.Fields("use root ops config-check help config conf log logs dashboard review menu b base i infra init plan apply destroy state output validate fmt"), name)
}

// Only explicitly configured commands can invoke a local native plugin.
func registry(a *core.App, command string) (map[string]view, error) {
	views := map[string]view{
		"logs":      {Days: 1},
		"dashboard": {Days: a.RunLog.RetentionDays, Web: true},
	}
	for _, name := range a.Extensions {
		_, used := a.Commands[name]
		if used || reserved(name) {
			return nil, fmt.Errorf("reserved view %q", name)
		}
		if name != command && command != "config-check" {
			continue
		}
		spec, err := core.ViewSchema()
		if err != nil {
			return nil, err
		}
		v := view{Days: 1}
		if err := a.LoadYAML("tf/customize/go/"+name+"/view.yaml", spec, &v); err != nil {
			return nil, fmt.Errorf("extension %s: %w", name, err)
		}
		if v.APIVersion != 1 || v.Days < 1 || v.Days > a.RunLog.RetentionDays {
			return nil, fmt.Errorf("extension %s: invalid apiVersion or days", name)
		}
		views[name] = v
	}
	for name := range a.Commands {
		if reserved(name) {
			return nil, fmt.Errorf("reserved or duplicate command %q", name)
		}
	}
	return views, nil
}

func printUsage(out io.Writer) {
	fmt.Fprintln(out, usage)
	fmt.Fprintln(out, "Tools:", strings.Join(tools.Names, ", "))
}

func use(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: tfgo use DIR | tfgo use --unset")
	}
	if args[0] == "--unset" {
		if err := core.SetDefaultRoot(""); err != nil {
			return err
		}
		fmt.Fprintln(out, "Default project cleared")
		return nil
	}
	root, err := core.ProjectPath(args[0])
	if err != nil {
		return err
	}
	if err := core.CheckProject(root); err != nil {
		return err
	}
	a, err := core.Open(root)
	if err != nil {
		return err
	}
	defer a.Close()
	if _, err := registry(a, "config-check"); err != nil {
		return err
	}
	if err := ops.Validate(a); err != nil {
		return err
	}
	if err := core.SetDefaultRoot(root); err != nil {
		return err
	}
	fmt.Fprintln(out, root)
	return nil
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && args[0] == "use" {
		return use(args[1:], out)
	}
	root := ""
	if len(args) > 0 && args[0] == "--root" {
		if len(args) < 2 {
			return errors.New("missing checkout directory")
		}
		var err error
		root, err = core.ProjectPath(args[1])
		if err != nil {
			return err
		}
		args = args[2:]
		if len(args) > 0 && args[0] == "use" {
			return errors.New("use does not accept --root")
		}
	} else {
		var err error
		root, err = core.FindRoot()
		if errors.Is(err, core.ErrNoProject) && len(args) == 1 && slices.Contains([]string{"help", "-h", "--help"}, args[0]) {
			printUsage(out)
			return nil
		}
		if err != nil {
			return err
		}
	}
	a, err := core.Open(root)
	if err != nil {
		return err
	}
	defer a.Close()
	name := "menu"
	if len(args) > 0 {
		name, args = args[0], args[1:]
	}
	views, err := registry(a, name)
	if err != nil {
		return err
	}
	reviewIndex := name == "review"
	switch name {
	case "root":
		if len(args) != 0 {
			return errors.New("usage: tfgo root")
		}
		fmt.Fprintln(out, a.Name())
		return nil
	case "ops":
		return ops.Run(a, args, in, out)
	case "config-check":
		if err := ops.Validate(a); err != nil {
			return err
		}
		if len(args) > 0 {
			return errors.New("expected config-check")
		}
		fmt.Fprintln(out, "configuration OK")
		return nil
	case "help", "-h", "--help":
		printUsage(out)
		if len(a.Commands) > 0 {
			fmt.Fprintln(out, "Project:", strings.Join(slices.Sorted(maps.Keys(a.Commands)), ", "))
		}
		if len(a.Extensions) > 0 {
			fmt.Fprintln(out, "Project views:", strings.Join(a.Extensions, ", "))
		}
		return nil
	case "conf", "config":
		return workspace.Config(a, args, out)
	case "review":
		if len(args) > 0 && args[0] != "--no-open" && args[0] != "--serve" {
			return workspace.Review(a, args, in, out)
		}
		name = "dashboard"
	}
	if name == "log" {
		name = "logs"
	}
	v, ok := views[name]
	if !ok {
		if slices.Contains(tools.Names, name) {
			return tools.Run(a, name, args, out)
		}
		if _, found := a.Commands[name]; found {
			c, err := a.PluginCommand(name, args)
			if err != nil {
				return err
			}
			c.Stdin, c.Stdout, c.Stderr = in, out, os.Stderr
			return c.Run()
		}
		a.AfterApply = func() { refreshSnapshots(a) }
		return workspace.Run(a, append([]string{name}, args...), in, out, os.Stderr)
	}
	query, err := v.parse(args)
	if err != nil {
		return err
	}
	if v.Offline && (name != "dashboard" || v.Serve) {
		return errors.New("--offline requires dashboard without --serve")
	}
	if v.Web {
		return showWeb(a, v, query, name, args, reviewIndex, out)
	}
	rows, err := runlog.Read(a, v.Days, query, v.Filter)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "No matching tf runs.")
	}
	for _, row := range rows {
		if v.Verbose {
			fmt.Fprintln(out, row.Verbose())
		} else {
			fmt.Fprintln(out, row.Text())
		}
	}
	return nil
}

func openDashboard(path string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", path).Run()
	case "windows":
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", path).Run()
	default:
		return exec.Command("xdg-open", path).Run()
	}
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		if workspace.ExitCode(err) != 2 {
			fmt.Fprintln(os.Stderr, "tfgo:", err)
		}
		os.Exit(workspace.ExitCode(err))
	}
}
