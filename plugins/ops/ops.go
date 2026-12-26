package ops

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/google/shlex"
	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/ui"
	"github.com/sahilm/fuzzy"
)

type router struct {
	*core.App
	config
	catalog
	in  io.Reader
	out io.Writer
}

func Run(a *core.App, args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && (args[0] == "logs" || args[0] == "log") {
		return logs(a, args[1:], out)
	}
	cfg, err := settings(a)
	if err != nil {
		return err
	}
	cat, err := discover(a, cfg)
	if err != nil {
		return err
	}
	r := router{a, cfg, cat, in, out}
	tty := term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
	if len(args) == 0 {
		if tty {
			return r.menu(unique(cat.Commands))
		}
		return r.help("")
	}
	name, rest := args[0], args[1:]
	if name == "root" {
		name = "misc"
	}
	if len(rest) == 1 && (rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help") {
		switch name {
		case "list", "search", "find", "pick", "-i", "--interactive":
			return r.help("")
		}
	}
	switch name {
	case "help", "-h", "--help":
		if len(rest) > 0 {
			return r.help(rest[0])
		}
		return r.help("")
	case "list":
		if len(rest) > 0 {
			if len(rest) != 1 || rest[0] != "--refresh" && rest[0] != "refresh" {
				return errors.New("usage: tfgo ops list [--refresh]")
			}
			if err := cat.save(a, cfg.Catalog); err != nil {
				return err
			}
			if _, err := fmt.Fprintln(out, "refreshed", cfg.Catalog); err != nil {
				return err
			}
		}
		return r.list(unique(cat.Commands))
	case "pick", "-i", "--interactive":
		return r.menu(unique(cat.Commands))
	case "search", "find":
		matches := r.search(strings.Join(rest, " "))
		if len(matches) == 0 {
			return errors.New("no matching OPS commands")
		}
		if tty {
			return r.menu(matches)
		}
		for i, c := range matches {
			if _, err := fmt.Fprintf(out, "%3d. tfgo ops %s\n", i+1, c.label()); err != nil {
				return err
			}
		}
		return nil
	}
	return r.route(name, rest)
}

func (r router) groupCommands(group string) []command {
	var cmds []command
	for _, c := range r.Commands {
		if c.group() == group {
			cmds = append(cmds, c)
		}
	}
	return cmds
}

func (r router) route(name string, rest []string) error {
	commands := r.groupCommands(name)
	grouped := len(commands) > 0
	if grouped {
		if len(rest) == 0 {
			return r.list(commands)
		}
		name, rest = rest[0], rest[1:]
		if len(rest) > 0 {
			for _, c := range commands {
				if c.Sub == name && c.Name == rest[0] {
					return r.execute(c, rest[1:], false)
				}
			}
		}
		if name == "-h" || name == "--help" {
			return r.list(commands)
		}
	} else {
		commands = r.Commands
	}
	var matches []command
	for _, c := range commands {
		if c.Name != name {
			continue
		}
		if grouped && c.Sub == "" {
			return r.execute(c, rest, false)
		}
		matches = append(matches, c)
	}
	if len(matches) == 1 {
		return r.execute(matches[0], rest, false)
	}
	if len(matches) > 1 {
		if err := r.list(matches); err != nil {
			return err
		}
		return fmt.Errorf("ambiguous command %q, specify the full route", name)
	}
	if name == "help" && grouped {
		return r.list(commands)
	}
	return fmt.Errorf("unknown OPS command %q. Try tfgo ops search %s", name, name)
}

func (r router) list(cmds []command) error {
	g, n := 0, 0
	for _, c := range cmds {
		g = max(g, len(c.group()))
		n = max(n, len(c.Name))
	}
	if len(cmds) == 0 {
		g, n = 5, 7
	}
	w := bufio.NewWriter(r.out)
	row := func(group, name, p string) { _, _ = fmt.Fprintf(w, "%-*s  %-*s  %s\n", g, group, n, name, p) }
	row("GROUP", "COMMAND", "PATH")
	row(strings.Repeat("-", g), strings.Repeat("-", n), "----")
	for _, c := range cmds {
		row(c.group(), c.Name, c.Path)
	}
	return w.Flush()
}
func (r router) help(group string) error {
	if group == "root" {
		group = "misc"
	}
	if group != "" {
		cmds := r.groupCommands(group)
		if len(cmds) == 0 {
			return fmt.Errorf("no commands in group %q", group)
		}
		return r.list(cmds)
	}
	lines := []string{"Usage: tfgo ops [GROUP [SUBGROUP] COMMAND [args...]]\n       tfgo ops list [--refresh] | search [QUERY] | pick | help [GROUP] | logs [ops|tf] [QUERY] [-d DAYS]"}
	var groups []string
	for _, c := range r.Commands {
		groups = append(groups, c.group())
	}
	slices.Sort(groups)
	lines = append(lines, "Groups: "+strings.Join(slices.Compact(groups), ", "))
	for _, example := range r.Examples {
		lines = append(lines, "  tfgo ops"+example)
	}
	_, err := fmt.Fprintln(r.out, strings.Join(lines, "\n"))
	return err
}
func unique(cmds []command) []command {
	seen := map[string]bool{}
	var result []command
	for _, c := range cmds {
		if !seen[c.Path] {
			result = append(result, c)
			seen[c.Path] = true
		}
	}
	return result
}

func (r router) search(q string) []command {
	cmds := unique(r.Commands)
	if q == "" {
		return cmds
	}
	var keys []string
	for _, c := range cmds {
		keys = append(keys, c.label()+" "+c.Path+" "+r.Search[c.Group])
	}
	var result []command
	for _, m := range fuzzy.Find(q, keys) {
		result = append(result, cmds[m.Index])
	}
	return result
}
func (r router) menu(cmds []command) error {
	if len(cmds) == 0 {
		return errors.New("no OPS commands found under scripts/")
	}
	var labels []string
	for _, c := range cmds {
		labels = append(labels, c.label())
	}
	for {
		label, err := ui.Pick(r.UI, "OPS", labels)
		if err != nil {
			return err
		}
		c := cmds[slices.Index(labels, label)]
		for {
			fmt.Fprint(os.Stderr, "tfgo ops ", label, " · arguments (Enter for none): ")
			line, err := bufio.NewReader(r.in).ReadString('\n')
			if err != nil {
				return err
			}
			args, err := shlex.Split(line)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				continue
			}
			result := r.execute(c, args, true)
			title := "Done"
			if result != nil {
				title = result.Error()
			}
			next, err := ui.Pick(r.UI, title, []string{"Quit", "Retry", "Back"})
			if err != nil || next == "Quit" {
				return result
			}
			if next == "Back" {
				break
			}
		}
	}
}
func (r router) execute(c command, args []string, menu bool) error {
	var cmd *exec.Cmd
	if name, ok := strings.CutPrefix(c.Path, pluginPrefix); ok {
		var err error
		cmd, err = r.PluginCommand(name, args)
		if err != nil {
			return err
		}
	} else {
		interpreter := "bash"
		if strings.HasSuffix(c.Path, ".py") {
			interpreter = "python3"
			if p := r.Python[c.Group]; p != "" {
				if info, err := os.Stat(filepath.Join(r.Name(), p)); err == nil && info.Mode().IsRegular() {
					interpreter = filepath.Join(r.Name(), p)
				}
			}
		}
		cmd = exec.Command(interpreter, append([]string{filepath.Join(r.Name(), c.Path)}, args...)...)
		cmd.Dir = r.Name()
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r.in, r.out, os.Stderr
	start := time.Now()
	err := cmd.Run()
	if r.RunLog.Enabled && c.Name != "help" && !slices.Contains(r.Log.Skip, c.Name) && !slices.Contains(args, "--help") && !slices.Contains(args, "-h") && (len(args) == 0 || args[0] != "help") {
		r.record(c, args, start, err, menu)
	}
	return err
}
