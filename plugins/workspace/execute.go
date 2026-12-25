package workspace

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/shlex"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/planaudit"
	"github.com/newbmiao/tfgo/plugins/runlog"
)

type execution struct {
	app               *core.App
	u                 Unit
	dir               string
	env               map[string]string
	in                io.Reader
	out, errOut       io.Writer
	event             runlog.Event
	elapsed, wait     time.Duration
	interrupts        <-chan os.Signal
	batch, wroteAudit bool
}

var errInterrupted = errors.New("cancelled")
var errPlanScope = errors.New("a saved plan path requires one workspace; use --save-plan without a path for separate plans")

func Run(a *core.App, args []string, in io.Reader, out, errOut io.Writer) error {
	r, err := Parse(a, args)
	if err != nil {
		return err
	}
	if len(r.Units) > 1 && (r.Op == "apply" || r.Op == "plan") {
		if err := checkPlanScope(r.Args); err != nil {
			return err
		}
	}
	if err = r.targets(a, errOut); err != nil {
		return err
	}
	return execute(a, r, in, out, errOut)
}

// A fixed path cannot identify a different plan for each selected workspace.
func checkPlanScope(args []string) error {
	for i := 0; i < len(args); i++ {
		v := args[i]
		key, _, eq := strings.Cut(v, "=")
		if key == "-out" || key == "--out" || (key == "--save-plan" && eq) || !strings.HasPrefix(v, "-") {
			return errPlanScope
		}
		if !eq {
			switch strings.TrimLeft(key, "-") {
			case "parallelism", "lock-timeout", "target", "replace", "var", "var-file", "exclude", "invoke":
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") && !savedPlanArg(args[i+1]) {
					i++
				}
			}
		}
	}
	return nil
}

func savedPlanArg(v string) bool {
	return !strings.HasPrefix(v, "-") && strings.HasSuffix(v, ".tfplan")
}

func execute(a *core.App, r Request, in io.Reader, out, errOut io.Writer) error {
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	id := rand.Text()
	source := "cli"
	if r.Menu {
		source = "menu"
	} else if os.Getenv("CODEX_TOOL_CALL_ID") != "" || os.Getenv("CODEX_THREAD_ID") != "" {
		source = "agent"
	}
	var failed []string
	var changes error
	applied, wroteAudit := false, false
	defer func() {
		if wroteAudit {
			if err := planaudit.Rotate(a); err != nil {
				fmt.Fprintln(errOut, "Audit cleanup failed:", err)
			}
		}
		if applied && a.AfterApply != nil {
			a.AfterApply()
		}
	}()
	for _, u := range r.Units {
		select {
		case <-interrupts:
			return errInterrupted
		default:
		}
		if r.Batch {
			fmt.Fprintf(errOut, "=== %s ===\n", u.Key())
		}
		x := execution{app: a, u: u, dir: filepath.Join(a.Name(), u.Path()), in: in, out: out, errOut: errOut, env: map[string]string{}}
		x.interrupts = interrupts
		x.batch = len(r.Units) > 1
		x.event = runlog.Event{RunID: id, Layer: u.Layer, Stack: u.Stack, Env: u.Env, Source: source, Command: r.Op, Args: slices.Clone(r.Args), Outcome: "OK"}
		start := time.Now()
		err := x.invoke(r.Op, slices.Clone(r.Args))
		wroteAudit = wroteAudit || x.wroteAudit
		if x.event.Outcome == "APPLIED" || x.event.Execution.Succeeded() {
			applied = true
		}
		x.event.ExitCode = ExitCode(err)
		if x.event.ExitCode == 130 {
			x.event.Outcome = "CANCELLED"
		} else if r.Op == "plan" && x.event.Outcome == "CHANGES" && x.event.ExitCode == 2 {
			changes, err = err, nil
		} else if err != nil && x.event.Execution.Succeeded() {
			x.event.Outcome = "PARTIAL"
		} else if err != nil {
			x.event.Outcome = "FAILED"
		}
		x.event.DurationMS.Total = (time.Since(start) - x.wait).Milliseconds()
		x.event.DurationMS.Terraform = x.elapsed.Milliseconds()
		a.Now = time.Now().In(a.Zone)
		if !slices.ContainsFunc(r.Args, func(v string) bool { return v == "-h" || v == "-help" || v == "--help" }) {
			if logErr := runlog.Append(a, x.event); logErr != nil {
				fmt.Fprintln(errOut, "Run log unavailable:", logErr)
			}
		}
		if err != nil {
			var child *exec.ExitError
			if !r.Batch || errors.Is(err, errPlanScope) || ExitCode(err) == 130 || (errors.As(err, &child) && child.ExitCode() < 0) {
				return err
			}
			if r.Op != "apply" {
				return fmt.Errorf("%s failed", u.Key())
			}
			failed = append(failed, u.Key())
			fmt.Fprintln(errOut, err)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed units: %s", strings.Join(failed, ", "))
	}
	return changes
}

func ExitCode(err error) int {
	if errors.Is(err, errInterrupted) {
		return 130
	}
	if err == nil {
		return 0
	}
	var e *exec.ExitError
	if errors.As(err, &e) {
		if e.ExitCode() < 0 {
			if status, ok := e.Sys().(syscall.WaitStatus); ok {
				return 128 + int(status.Signal())
			}
			return 1
		}
		return e.ExitCode()
	}
	return 1
}

func (x *execution) tool(name string, in io.Reader, out io.Writer, args ...string) error {
	c := exec.Command(name, args...)
	if name == "terraform" {
		c.Dir = x.app.Name()
	}
	c.Stdin, c.Stdout, c.Stderr = in, out, x.errOut
	for k, v := range x.env {
		if k == "PWD" && c.Dir != "" {
			v = c.Dir
		}
		c.Env = append(c.Env, k+"="+v)
	}
	select {
	case <-x.interrupts:
		return errInterrupted
	default:
	}
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	// The terminal already delivers Ctrl+C to the foreground process group.
	// Forwarding it again would force Terraform to abort its cleanup.
	select {
	case err := <-done:
		select {
		case <-x.interrupts:
			return errInterrupted
		default:
			return err
		}
	case <-x.interrupts:
		fmt.Fprintln(x.errOut, "Cancelling… Press Ctrl+C again to force quit (risk of data loss).")
		select {
		case <-done:
		case <-x.interrupts:
			_ = c.Process.Kill()
			<-done
		}
		return errInterrupted
	}
}
func (x *execution) tf(out io.Writer, args ...string) error {
	fmt.Fprintf(x.errOut, "> [%s] terraform %s\n", x.u.Label(), runlog.Preview(x.app.Name(), args[0], args[1:]))
	start := time.Now()
	defer func() {
		elapsed := time.Since(start)
		x.elapsed += elapsed
		x.event.DurationMS.Record(args[0], elapsed)
	}()
	return x.tool("terraform", x.in, out, append([]string{"-chdir=" + x.dir}, args...)...)
}

var variable = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")

func (x *execution) loadEnv() error {
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		x.env[k] = v
	}
	for _, dir := range []string{x.u.Layer, x.u.Config()} {
		data, err := x.app.ReadFile(filepath.Join(dir, ".env"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
			if !ok || !variable.MatchString(k) || strings.Contains(v, "$(") || strings.ContainsRune(v, 96) {
				return fmt.Errorf("unsupported .env assignment on line %d", i+1)
			}
			if x.app.Workspace.Profile != "project" && !strings.HasPrefix(k, "TF_VAR_") {
				continue
			}
			if strings.HasPrefix(k, "TF_POLICY_") || k == "TF_STATE_CONFIRM" || strings.HasPrefix(k, "TF_CONFTEST_") {
				continue
			}
			if len(v) >= 2 && v[0] == v[len(v)-1] && (v[0] == '"' || v[0] == 39) {
				v = v[1 : len(v)-1]
			}
			x.env[k] = v
		}
	}
	return nil
}

func (x *execution) invoke(op string, flags []string) error {
	if slices.Contains(flags, "-detailed-exitcode") && slices.ContainsFunc(flags, func(v string) bool { return v == "--save-plan" || strings.HasPrefix(v, "--save-plan=") }) {
		return errors.New("cannot combine --save-plan and -detailed-exitcode")
	}
	if err := x.loadEnv(); err != nil {
		return err
	}
	// TFGo may split apply into plan and apply. Parse apply defaults once so
	// planning options reach the plan and cannot silently disappear.
	if op == "apply" && x.env["TF_CLI_ARGS_apply"] != "" {
		defaults, err := shlex.Split(x.env["TF_CLI_ARGS_apply"])
		if err != nil {
			return errors.New("invalid TF_CLI_ARGS_apply")
		}
		if slices.ContainsFunc(defaults, savedPlanArg) {
			return errors.New("pass saved plans explicitly, not through TF_CLI_ARGS_apply")
		}
		flags = append(defaults, flags...)
		delete(x.env, "TF_CLI_ARGS_apply")
	}
	if x.batch && (op == "apply" || op == "plan") {
		if err := checkPlanScope(flags); err != nil {
			return err
		}
		for _, k := range []string{"TF_CLI_ARGS", "TF_CLI_ARGS_plan"} {
			if x.env[k] == "" {
				continue
			}
			extra, err := shlex.Split(x.env[k])
			if err != nil {
				return fmt.Errorf("invalid %s", k)
			}
			if err := checkPlanScope(extra); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
	}
	project := x.app.Workspace.Profile == "project"
	if err := guard(op, flags, x.env, !project); err != nil {
		return err
	}
	dir := filepath.Join(x.app.Name(), x.u.Config())
	backend := filepath.Join(dir, "backend.hcl")
	vars, err := filepath.Glob(filepath.Join(dir, "*.auto.tfvars"))
	if err != nil {
		return err
	}
	if x.app.Workspace.RequireVars && x.u.Env != "" && !exists(filepath.Join(dir, "terraform.auto.tfvars")) {
		return errors.New("missing environment tfvars")
	}
	var files []string
	for _, path := range vars {
		if project && x.u.Env == "" {
			continue
		}
		if !project {
			path, err = filepath.Rel(x.dir, path)
			if err != nil {
				return err
			}
		}
		files = append(files, "-var-file="+path)
	}
	var saved string
	if op == "apply" || op == "show" {
		for i, v := range flags {
			if savedPlanArg(v) {
				if saved != "" {
					return errors.New("multiple saved plans")
				}
				if !filepath.IsAbs(v) {
					projectPlan := filepath.Join(x.app.Name(), v)
					if !exists(v) {
						v = projectPlan
					} else if local, e := os.Stat(v); e == nil {
						if other, e := os.Stat(projectPlan); e == nil && !os.SameFile(local, other) {
							return errors.New("ambiguous saved plan path; specify an absolute path")
						}
					}
				}
				saved, err = filepath.Abs(v)
				if err != nil || !exists(saved) {
					return errors.New("saved plan not found")
				}
				flags[i] = saved
			}
		}
	}
	if saved != "" && op == "apply" {
		flags = slices.DeleteFunc(flags, func(s string) bool { return s == saved })
		if err := validateSavedApply(flags); err != nil {
			return err
		}
	}
	if saved == "" && (op == "plan" || op == "apply" || (!project && op == "validate") ||
		(project && slices.Contains([]string{"refresh", "console", "import"}, op))) {
		flags = append(files, flags...)
	}
	if op == "plan" || op == "apply" || op == "validate" {
		if err := x.sourcePolicy(saved); err != nil {
			return err
		}
	}
	if op == "init" || slices.Contains([]string{"plan", "apply", "validate", "console", "import", "refresh", "state"}, op) || op == "output" && (!project || x.u.Env != "") {
		args := []string{"init"}
		if !project || op != "init" && (x.u.Env == "" || op == "output") {
			args = append(args, "-input=false")
		}
		args = append(args, "-reconfigure")
		if project || exists(backend) {
			args = append(args, "-backend-config="+backend)
		}
		if op == "init" {
			return x.tf(x.out, append(args, flags...)...)
		}
		destination := x.out
		if op == "output" || op == "state" && (x.u.Env == "" || !project || len(flags) > 0 && flags[0] == "list") {
			destination = io.Discard
		}
		if err := x.tf(destination, args...); err != nil {
			return err
		}
	}
	if op == "plan" || op == "apply" {
		return x.plan(op, flags, saved)
	}
	if op == "refresh" && project && x.u.Env == "" {
		flags = append([]string{"-compact-warnings"}, flags...)
	}
	return x.tf(x.out, append([]string{op}, flags...)...)
}
