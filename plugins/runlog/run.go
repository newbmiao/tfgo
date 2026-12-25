package runlog

import (
	"encoding/json"
	"errors"
	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/applyaudit"
	"github.com/newbmiao/tfgo/plugins/planaudit"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const Folder = core.RuntimeDir + "/runs/"

type Event struct {
	Execution  applyaudit.Results `json:"execution,omitempty"`
	Version    int                `json:"version"`
	RunID      string             `json:"runId"`
	Timestamp  time.Time          `json:"timestamp"`
	Layer      string             `json:"layer"`
	Stack      string             `json:"stack"`
	Env        string             `json:"environment,omitempty"`
	Command    string             `json:"command"`
	Args       []string           `json:"args,omitempty"`
	Outcome    string             `json:"outcome"`
	Timing     string             `json:"timing,omitempty"` // v1 only
	ExitCode   int                `json:"exitCode"`
	DurationMS Durations          `json:"durationMs"`
	Changes    *planaudit.Changes `json:"changes,omitempty"`
	Source     string             `json:"source"`
	PlanID     string             `json:"planId,omitempty"`
	ReviewID   string             `json:"reviewId,omitempty"` // HTML-only runs, without a saved JSON plan.
}
type Row struct {
	Event
	legacyCounts planaudit.Counts
	Review       string
}

type Durations struct {
	Total     int64  `json:"total"`
	Terraform int64  `json:"terraform"`
	Init      *int64 `json:"init,omitempty"`
	Plan      *int64 `json:"plan,omitempty"`
	Show      *int64 `json:"show,omitempty"`
	Apply     *int64 `json:"apply,omitempty"`
}

func (d *Durations) Record(command string, elapsed time.Duration) {
	ms := elapsed.Milliseconds()
	switch command {
	case "init":
		d.Init = &ms
	case "plan":
		d.Plan = &ms
	case "show":
		d.Show = &ms
	case "apply":
		d.Apply = &ms
	}
}

var (
	label       = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
	outcome     = regexp.MustCompile(`^(OK|CHANGES|PARTIAL|APPLIED|FAILED(\([0-9]+\))?|CANCELLED|SKIPPED|NO_CHANGE|INTERRUPTED|EXIT [0-9]+)$`)
	cmd         = regexp.MustCompile(`^(plan|apply|init|fmt|state|show|output|destroy|refresh|import|console|workspace|providers|graph|version|taint|untaint|force-unlock|dashboard|review|checkov|tfsec|test|unsupported)$`)
	timing      = regexp.MustCompile(`^total=(n/a|[0-9.]+m?s)( tf=(n/a|[0-9.]+m?s))?( \(([a-z]+=[0-9.]+m?s ?)+\))?$`)
	source      = regexp.MustCompile(`^(agent|terminal|non-tty|tfgo)(, menu)?$`)
	safeFlag    = regexp.MustCompile(`^(-((refresh|lock|input)=(true|false)|refresh-only|detailed-exitcode|destroy|json|check|recursive|diff|reconfigure|upgrade|no-color|compact-warnings|auto-approve|raw|verbose|parallelism=[0-9]+|lock-timeout=[0-9]+[smh]?)|--save-plan)(\(x[0-9]+\))?$`)
	privateFlag = regexp.MustCompile(`^-(var|var-file|backend-config|out|state|state-out|backup|id)$`)
)

func (e *Event) sanitize() error {
	if !label.MatchString(e.RunID) || e.Timestamp.IsZero() || !cmd.MatchString(e.Command) || !outcome.MatchString(e.Outcome) {
		return errors.New("invalid run metadata")
	}
	switch e.Version {
	case 1:
		if !timing.MatchString(e.Timing) || !source.MatchString(e.Source) {
			return errors.New("invalid legacy timing or source")
		}
		if e.Layer == "b" {
			e.Layer = "base"
		} else if e.Layer == "i" {
			e.Layer = "infra"
		}
		e.Changes = nil
	case 2, 3:
		d := e.DurationMS
		if e.Source != "cli" && e.Source != "menu" && e.Source != "agent" {
			return errors.New("invalid source")
		}
		if d.Terraform < 0 || d.Total < d.Terraform || e.ExitCode < 0 || e.Timing != "" {
			return errors.New("invalid run metrics")
		}
		for _, ms := range []*int64{d.Init, d.Plan, d.Show, d.Apply} {
			if ms != nil && (*ms < 0 || *ms > d.Terraform) {
				return errors.New("invalid phase duration")
			}
		}
		if e.Changes != nil {
			e.Changes.Redact()
		}
	default:
		return errors.New("unsupported log version")
	}
	switch e.Layer {
	case "base":
		if !label.MatchString(e.Stack) || e.Env != "" {
			return errors.New("invalid base workspace")
		}
	case "infra":
		if !label.MatchString(e.Stack) || !label.MatchString(e.Env) {
			return errors.New("invalid infra workspace")
		}
	case "":
		if e.Stack != "" || e.Env != "" {
			return errors.New("missing layer")
		}
	default:
		return errors.New("invalid workspace layer")
	}
	if e.PlanID != "" && !core.PlanID.MatchString(e.PlanID) {
		return errors.New("invalid plan ID")
	}
	if e.ReviewID != "" && !core.PlanID.MatchString(e.ReviewID) {
		return errors.New("invalid review ID")
	}
	e.redactArgs()
	return e.Execution.Sanitize()
}

// Preview shares the log allowlist and never modifies the process arguments.
func Preview(root, command string, args []string) string {
	e := Event{Command: command, Args: append([]string(nil), args...)}
	e.redactArgs()
	// Only expose checkout-local file paths in the terminal. Persisted logs stay masked.
	for i, arg := range args {
		key, path, eq := strings.Cut(arg, "=")
		prefix := ""
		switch {
		case eq && (key == "-out" || key == "-backend-config"):
			prefix = key + "="
		case !eq && i == len(args)-1 && (command == "show" || command == "apply") && strings.HasSuffix(arg, ".tfplan"):
			path = arg
		default:
			continue
		}
		if !filepath.IsAbs(path) || strings.ContainsAny(path, "=\r\n\t\x1b") {
			continue
		}
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
			e.Args[i] = prefix + filepath.ToSlash(rel)
		}
	}
	return strings.Join(append([]string{command}, e.Args...), " ")
}

func (e *Event) redactArgs() {
	for i, v := range e.Args {
		k, val, has := strings.Cut(v, "=")
		switch {
		case safeFlag.MatchString(v):
			continue
		case privateFlag.MatchString(k):
			e.Args[i] = k + "='<redacted>'"
		case has && (k == "-target" || k == "-replace"):
			e.Args[i] = k + "=" + core.Address(strings.Trim(val, "'"))
		case e.Command == "state" && i == 0 && (v == "show" || v == "list" || v == "mv" || v == "rm" || v == "pull" || v == "push" || v == "replace-provider"):
			continue
		case e.Command == "state" && i > 0 && (e.Args[0] == "list" || e.Args[0] == "show"):
			e.Args[i] = core.Address(strings.Trim(v, "'"))
		default:
			e.Args[i] = "'<redacted>'"
		}
	}
}

func Append(a *core.App, e Event) error {
	if !a.RunLog.Enabled {
		return nil
	}
	switch e.Command {
	case "help", "validate", "lint":
		return nil
	}
	e.Version = 3
	e.Timestamp = a.Now
	if !a.PlanAudit.SaveJSON {
		e.PlanID = ""
	}
	if err := e.sanitize(); err != nil {
		return err
	}
	if err := a.Prepare("runs"); err != nil {
		return err
	}
	path := Folder + a.Now.Format(time.DateOnly) + ".jsonl"
	if st, err := a.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return errors.New("unsafe log path")
	}
	f, err := a.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(e)
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	dir, err := a.Root.Open(Folder)
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	oldest := a.Now.AddDate(0, 0, 1-a.RunLog.RetentionDays).Format(time.DateOnly)
	for _, item := range entries {
		name := item.Name()
		if _, err := time.Parse("2006-01-02.jsonl", name); err == nil && name < oldest && item.Type().IsRegular() {
			if err = a.Remove(Folder + name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
