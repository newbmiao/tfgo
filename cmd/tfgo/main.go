package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/ops"
	"github.com/newbmiao/tfgo/plugins/runlog"
	"github.com/newbmiao/tfgo/plugins/tools"
	"github.com/newbmiao/tfgo/plugins/workspace"
)

const usage = `tfgo · Terraform workspaces
  tfgo version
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
    -o and -oj open an output picker without a name. Selected sensitive values are shown in plain text.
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
	return slices.Contains(tools.Names, name) || slices.Contains(strings.Fields("version use root ops config-check help config conf log logs dashboard review menu b base i infra init plan apply destroy state output validate fmt"), name)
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
		v := view{Days: 1}
		if err := a.LoadYAML("tf/customize/go/"+name+"/view.yaml", core.ViewSchema, &v); err != nil {
			return nil, fmt.Errorf("extension %s: %w", name, err)
		}
		if v.APIVersion != 1 || !a.ValidDays(v.Days) {
			return nil, fmt.Errorf("extension %s: invalid apiVersion or days", name)
		}
		views[name] = v
	}
	for name := range a.Commands {
		if reserved(name) {
			return nil, fmt.Errorf("reserved or duplicate command %q", name)
		}
	}
	if command == "config-check" {
		return views, ops.Validate(a)
	}
	return views, nil
}

func printUsage(out io.Writer, a *core.App) error {
	lines := []string{usage, "Tools: " + strings.Join(tools.Names, ", ")}
	if a != nil && len(a.Commands) > 0 {
		lines = append(lines, "Project: "+strings.Join(slices.Sorted(maps.Keys(a.Commands)), ", "))
	}
	if a != nil && len(a.Extensions) > 0 {
		lines = append(lines, "Project views: "+strings.Join(a.Extensions, ", "))
	}
	_, err := fmt.Fprintln(out, strings.Join(lines, "\n"))
	return err
}

// Go supplies the next patch in pseudo-versions after a stable tag.
func displayVersion(version string) string {
	base, dirty := strings.CutSuffix(version, "+dirty")
	pseudo := regexp.MustCompile(`^(v[0-9]+\.[0-9]+\.[0-9]+)-(?:0\.)?[0-9]{14}-([a-f0-9]{7})[a-f0-9]{5}$`)
	m := pseudo.FindStringSubmatch(base)
	if m == nil {
		return version
	}
	next := m[1]
	if next == "v0.0.0" {
		next = "v0.0.1"
	}
	v := next + "-dev+" + m[2]
	if dirty {
		v += ".dirty"
	}
	return v
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && (args[0] == "version" || args[0] == "--version") {
		if len(args) != 1 {
			return errors.New("usage: tfgo version")
		}
		version := "(devel)"
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
			version = displayVersion(info.Main.Version)
		}
		_, err := fmt.Fprintln(out, "tfgo", version)
		return err
	}
	var root string
	var err error
	use := len(args) > 0 && args[0] == "use"
	switch {
	case use:
		if len(args) != 2 {
			return errors.New("usage: tfgo use DIR | tfgo use --unset")
		}
		if args[1] == "--unset" {
			if err := core.SetDefaultRoot(""); err != nil {
				return err
			}
			_, err = fmt.Fprintln(out, "Default project cleared")
			return err
		}
		root, err = core.ProjectPath(args[1])
		if err == nil {
			err = core.CheckProject(root)
		}
	case len(args) > 0 && args[0] == "--root":
		if len(args) < 2 {
			return errors.New("missing checkout directory")
		}
		root, err = core.ProjectPath(args[1])
		args = args[2:]
		if err == nil && len(args) > 0 && args[0] == "use" {
			return errors.New("use does not accept --root")
		}
	default:
		root, err = core.FindRoot()
		if errors.Is(err, core.ErrNoProject) && len(args) == 1 && slices.Contains([]string{"help", "-h", "--help"}, args[0]) {
			return printUsage(out, nil)
		}
	}
	if err != nil {
		return err
	}
	a, err := core.Open(root)
	if err != nil {
		return err
	}
	defer a.Close() //nolint:errcheck // Release the checkout directory handle.
	if !use {
		return dispatch(a, args, in, out)
	}
	if _, err := registry(a, "config-check"); err != nil {
		return err
	}
	if err := core.SetDefaultRoot(root); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, root)
	return err
}

func dispatch(a *core.App, args []string, in io.Reader, out io.Writer) error {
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
		_, err = fmt.Fprintln(out, a.Name())
		return err
	case "ops":
		return ops.Run(a, args, in, out)
	case "config-check":
		if len(args) > 0 {
			return errors.New("expected config-check")
		}
		_, err = fmt.Fprintln(out, "configuration OK")
		return err
	case "help", "-h", "--help":
		return printUsage(out, a)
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
	return v.show(a, name, args, reviewIndex, out)
}

func (v view) show(a *core.App, name string, args []string, reviewIndex bool, out io.Writer) error {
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
		_, err = fmt.Fprintln(out, "No matching tf runs.")
		return err
	}
	format := runlog.Row.Text
	if v.Verbose {
		format = runlog.Row.Verbose
	}
	for _, row := range rows {
		if _, err := fmt.Fprintln(out, format(row)); err != nil {
			return err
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
		code := workspace.ExitCode(err)
		if code != 2 {
			fmt.Fprintln(os.Stderr, "tfgo:", err)
		}
		os.Exit(code)
	}
}
