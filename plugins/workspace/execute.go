package workspace

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/ui"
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

// Progress and secondary diagnostics must not change the command's exit status.
func diagnostic(w io.Writer, args ...any) {
	_, _ = fmt.Fprintln(w, args...)
}

const (
	changesFound = "CHANGES"
	appliedOK    = "APPLIED"
	noChange     = "NO_CHANGE"
)

var errInterrupted = errors.New("cancelled")
var errPlanScope = errors.New("a saved plan path requires one workspace; use --save-plan without a path for separate plans")

func Run(a *core.App, args []string, in io.Reader, out, errOut io.Writer) error {
	r, err := Parse(a, args)
	if err != nil {
		return err
	}
	if len(r.Units) > 1 && r.planning() {
		if err := checkPlanScope(r.Args); err != nil {
			return err
		}
	}
	if err = r.targets(a, errOut); err != nil {
		return err
	}
	return execute(a, r, in, out, errOut)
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
				diagnostic(errOut, "Audit cleanup failed:", err)
			}
		}
		if applied && a.AfterApply != nil {
			a.AfterApply()
		}
	}()
	for _, u := range r.Units {
		if interrupted(interrupts) {
			return errInterrupted
		}
		if r.Batch {
			diagnostic(errOut, "===", u.Key(), "===")
		}
		x := execution{
			app: a, u: u, dir: filepath.Join(a.Name(), u.Path()), env: map[string]string{},
			in: in, out: out, errOut: errOut, interrupts: interrupts, batch: len(r.Units) > 1,
			event: runlog.Event{
				RunID: id, Layer: u.Layer, Stack: u.Stack, Env: u.Env,
				Source: source, Command: r.Op, Args: r.Args,
			},
		}
		err := x.runUnit(r)
		wroteAudit = wroteAudit || x.wroteAudit
		applied = applied || x.event.Outcome == appliedOK || x.event.Execution.Succeeded()
		if err == nil {
			continue
		}
		// runUnit only preserves CHANGES on an error for detailed exit code 2.
		if x.event.Outcome == changesFound {
			changes = err
			continue
		}
		var child *exec.ExitError
		if !r.Batch || errors.Is(err, errPlanScope) || x.event.ExitCode == 130 || (errors.As(err, &child) && child.ExitCode() < 0) {
			return err
		}
		if r.Op != "apply" {
			return fmt.Errorf("%s failed", u.Key())
		}
		failed = append(failed, u.Key())
		diagnostic(errOut, err)
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed units: %s", strings.Join(failed, ", "))
	}
	return changes
}

func (x *execution) runUnit(r Request) error {
	start := time.Now()
	result, err := x.invoke(r)
	event := &x.event
	event.ExitCode = ExitCode(err)
	// Only plan can report changes. Exit 2 from init, show or a policy is a failure.
	switch {
	case result != "":
		event.Outcome = result
	case event.ExitCode == 130:
		event.Outcome = "CANCELLED"
	case err != nil && event.Execution.Succeeded():
		event.Outcome = "PARTIAL"
	case err != nil:
		event.Outcome = "FAILED"
	case r.Op == "apply":
		event.Outcome = appliedOK
	default:
		event.Outcome = "OK"
	}
	event.DurationMS.Total = (time.Since(start) - x.wait).Milliseconds()
	event.DurationMS.Terraform = x.elapsed.Milliseconds()
	x.app.Now = time.Now().In(x.app.Zone)
	if logErr := runlog.Append(x.app, *event); logErr != nil {
		diagnostic(x.errOut, "Run log unavailable:", logErr)
	}
	return err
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

func interrupted(signals <-chan os.Signal) bool {
	select {
	case <-signals:
		return true
	default:
		return false
	}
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
	if interrupted(x.interrupts) {
		return errInterrupted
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
		if interrupted(x.interrupts) {
			return errInterrupted
		}
		return err
	case <-x.interrupts:
		diagnostic(x.errOut, "Cancelling… Press Ctrl+C again to force quit (risk of data loss).")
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
	diagnostic(x.errOut, "> ["+x.u.Label()+"] terraform", runlog.Preview(x.app.Name(), args[0], args[1:]))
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
		if err := x.parseEnv(string(data)); err != nil {
			return err
		}
	}
	// Each environment selects its own backend in a shared working directory.
	if x.u.Env != "" && x.env["TF_DATA_DIR"] == "" {
		x.env["TF_DATA_DIR"] = filepath.Join(x.dir, ".terraform", x.u.Env)
	}
	return nil
}

func (x *execution) parseEnv(data string) error {
	for i, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		if !ok || !variable.MatchString(k) || strings.Contains(v, "$(") || strings.ContainsRune(v, 96) {
			return fmt.Errorf("unsupported .env assignment on line %d", i+1)
		}
		if !x.app.ProjectProfile() && !strings.HasPrefix(k, "TF_VAR_") {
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
	return nil
}

// Each unit prepares its own copy. Keep the original request for logging and the next unit.
func (x *execution) invoke(r Request) (string, error) {
	if err := x.loadEnv(); err != nil {
		return "", err
	}
	if err := x.prepareFlags(&r); err != nil {
		return "", err
	}
	var opts planOptions
	if r.planning() {
		if err := opts.parse(r, x.dir); err != nil {
			return "", err
		}
	}
	if r.planning() || r.Op == "validate" {
		if err := x.sourcePolicy(r.saved); err != nil {
			return "", err
		}
	}
	if err := x.initialize(r); err != nil || r.Op == "init" {
		return "", err
	}
	if r.planning() {
		return x.plan(r, opts)
	}
	if r.PickOutput {
		return "", x.pickOutput(r.Args)
	}
	return "", x.tf(x.out, append([]string{r.Op}, r.Args...)...)
}

func (x *execution) pickOutput(flags []string) error {
	var data bytes.Buffer
	if err := x.tf(&data, "output", "-json"); err != nil {
		return err
	}
	var outputs map[string]struct{}
	if err := json.Unmarshal(data.Bytes(), &outputs); err != nil {
		return errors.New("could not read Terraform output names")
	}
	if len(outputs) == 0 {
		_, err := fmt.Fprintln(x.errOut, "No Terraform outputs.")
		return err
	}
	name, err := ui.Pick(x.app.UI, "Select output", slices.Sorted(maps.Keys(outputs)))
	if errors.Is(err, ui.ErrCancelled) {
		return errInterrupted
	}
	if err != nil {
		return err
	}
	flags = append(flags, name)
	x.event.Args = flags
	return x.tf(x.out, append([]string{"output"}, flags...)...)
}

func (x *execution) initialize(r Request) error {
	op, flags := r.Op, r.Args
	project := x.app.ProjectProfile()
	switch op {
	case "output":
		if project && x.u.Env == "" {
			return nil
		}
	case "init", "plan", "apply", "validate", "console", "import", "refresh", "state":
	default:
		return nil
	}
	args := []string{"init"}
	if !project || op != "init" && (x.u.Env == "" || op == "output") {
		args = append(args, "-input=false")
	}
	args = append(args, "-reconfigure")
	backend := filepath.Join(x.app.Name(), x.u.Backend())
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
	return x.tf(destination, args...)
}
