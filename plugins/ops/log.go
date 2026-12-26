package ops

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/newbmiao/tfgo/internal/core"
)

const retention = 30

var digits = regexp.MustCompile("^[0-9]+$")
var safeValues = map[string]*regexp.Regexp{
	"--format": regexp.MustCompile("^(json|table|tsv|csv|yaml)$"),
	"--hours":  digits, "--days": digits, "--max-events": digits,
}
var safeFlags = []string{"-h", "--help", "-n", "--dry-run", "-y", "--yes", "--plan", "--apply", "--verbose", "--json", "--all", "--no-open"}
var secretFlags = []string{"--password", "--token", "--secret", "--api-key", "--access-token", "--key"}

func (cfg logConfig) safeArgs(args []string) string {
	var words []string
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	for len(args) > 0 {
		tok := args[0]
		args = args[1:]
		key, value, inline := strings.Cut(tok, "=")
		secret := slices.Contains(secretFlags, key)
		if !secret && (slices.Contains(safeFlags, tok) || slices.Contains(cfg.Flags, tok)) {
			words = append(words, tok)
			continue
		}
		allowed, configured := cfg.Values[key]
		rule := safeValues[key]
		if secret || configured || rule != nil {
			if !inline && len(args) > 0 {
				value, args = args[0], args[1:]
			}
			if !secret {
				words = append(words, key)
				if slices.Contains(allowed, value) || (!configured && rule != nil && rule.MatchString(value)) {
					words = append(words, value)
					continue
				}
			}
		}
		if len(words) == 0 || words[len(words)-1] != "<redacted>" {
			words = append(words, "<redacted>")
		}
	}
	return strings.Join(words, " ")
}
func (r router) record(c command, args []string, start time.Time, err error, menu bool) {
	a := r.App
	now := time.Now().In(a.Zone)
	source := "non-tty"
	if os.Getenv("CODEX_TOOL_CALL_ID") != "" {
		source = "agent"
	} else if term.IsTerminal(os.Stdin.Fd()) {
		source = "terminal"
	}
	if menu {
		source += ", menu"
	}
	status := "OK"
	if err != nil {
		code := 1
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		status = fmt.Sprintf("EXIT %d", code)
		if code < 0 || code == 130 {
			status = "INTERRUPTED"
		}
	}
	action := strings.TrimSpace("tfgo ops " + strings.Join(strings.Fields(c.label()), " ") + " " + r.Log.safeArgs(args))
	const dir = "tmp/executions/ops"
	line := fmt.Appendf(nil, "%s  %s  %.2fs  %s  [%s]\n", now.Format(time.RFC3339), status, now.Sub(start).Seconds(), action, source)
	_ = a.AppendLog(dir, ".log", now, retention, line)
}

func logs(a *core.App, args []string, out io.Writer) error {
	days := 1
	kind, query := "ops", ""
	var pos []string
	for len(args) > 0 {
		token := args[0]
		args = args[1:]
		switch token {
		case "-d", "--days":
			if len(args) == 0 {
				return errors.New("missing days")
			}
			days, _ = strconv.Atoi(args[0])
			args = args[1:]
			if days < 1 || days > retention {
				return fmt.Errorf("days must be 1..%d", retention)
			}
		case "--help", "-h":
			_, err := fmt.Fprintln(out, "tfgo ops logs [ops|tf] [QUERY] [-d DAYS]")
			return err
		default:
			pos = append(pos, token)
		}
	}
	if len(pos) > 0 && (pos[0] == "tf" || pos[0] == "ops") {
		kind, pos = pos[0], pos[1:]
	}
	if len(pos) > 1 {
		return errors.New("expected one log query")
	}
	if len(pos) > 0 {
		query = strings.ToLower(pos[0])
	}
	found := false
	for i := days - 1; i >= 0; i-- {
		path := "tmp/executions/" + kind + "/" + a.Now.In(a.Zone).AddDate(0, 0, -i).Format(time.DateOnly) + ".log"
		f, err := a.Regular(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.Contains(strings.ToLower(line), query) {
				continue
			}
			if _, err = fmt.Fprintln(out, line); err != nil {
				break
			}
			found = true
		}
		core.CloseReader(f)
		if err := errors.Join(err, scanner.Err()); err != nil {
			return err
		}
	}
	if !found {
		_, err := fmt.Fprintf(out, "No matching %s runs in the selected dates.\n", kind)
		return err
	}
	return nil
}
