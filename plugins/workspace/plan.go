package workspace

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/ui"
	"github.com/newbmiao/tfgo/plugins/applyaudit"
	"github.com/newbmiao/tfgo/plugins/planaudit"
)

func digest(path string) ([sha256.Size]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer core.CloseReader(f)
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return [sha256.Size]byte{}, err
	}
	return [sha256.Size]byte(h.Sum(nil)), nil
}

func (x *execution) plan(r Request, opts planOptions) (string, error) {
	policies, err := filepath.Glob(filepath.Join(x.dir, "policies", "*.rego"))
	if err != nil {
		return "", err
	}
	gated := len(policies) > 0 && x.env["TF_CONFTEST_AUTO"] != "0"
	if err := x.app.Prepare("plans"); err != nil {
		return "", err
	}
	temporary := opts.output == "" && !opts.export
	if r.saved == "" && temporary && !x.app.PlanAudit.SaveJSON && !gated {
		return x.nativePlan(r, opts.detailed)
	}
	id := planaudit.ID()
	stem := fmt.Sprintf("%s.%s.%s.%s", x.u.Label(), r.Op, time.Now().In(x.app.Zone).Format("20060102-150405"), id)
	prefix := filepath.Join(x.app.Name(), planaudit.Native, stem)
	path := r.saved
	var planErr error
	if path == "" {
		path = cmp.Or(opts.output, prefix+".tfplan")
		planErr = x.createPlan(path, opts)
		if planErr != nil && ExitCode(planErr) != 2 {
			return "", planErr
		}
		if temporary {
			defer x.removePlanFile(path)
		} else {
			diagnostic(x.errOut, "Saved plan file:", path)
		}
		if planErr == nil {
			return noChange, nil
		}
	}
	// Only apply needs to compare the artifact before and after review.
	var before [sha256.Size]byte
	if r.Op == "apply" {
		before, err = digest(path)
		if err != nil {
			return "", err
		}
	}
	plan, err := x.reviewPlan(path, prefix, id, gated)
	if err != nil {
		return "", err
	}
	if r.Op == "plan" {
		if opts.detailed {
			return changesFound, planErr
		}
		return changesFound, nil
	}
	return x.applyReviewed(path, before, plan, opts, r.saved == "")
}

// Reviewed applies always use JSON internally, even with -json=false.
func (x *execution) applyReviewed(path string, before [sha256.Size]byte, plan *planaudit.Document, opts planOptions, prompt bool) (string, error) {
	if prompt {
		switch x.confirmPlan() {
		case ui.Skip:
			return "SKIPPED", nil
		case ui.Cancel:
			return "", errInterrupted
		}
	}
	after, err := digest(path)
	if err != nil || before != after {
		return "", errors.New("saved plan changed during review")
	}
	cmd := append([]string{"apply", "-json", "-compact-warnings"}, opts.apply...)
	stream := applyaudit.New(x.out, opts.raw)
	err = x.tf(stream, append(cmd, path)...)
	x.event.Execution = stream.Finish(plan, ExitCode(err))
	return "", err
}

func (x *execution) nativePlan(r Request, detailed bool) (string, error) {
	cmd := []string{r.Op, "-compact-warnings"}
	if r.Op == "plan" {
		cmd = []string{r.Op, "-input=false", "-compact-warnings"}
	}
	err := x.tf(x.out, append(cmd, r.Args...)...)
	if detailed && r.Op == "plan" {
		switch ExitCode(err) {
		case 0:
			return noChange, nil
		case 2:
			return changesFound, err
		}
	}
	return "", err
}

// A cleanup failure must not change the outcome of a completed apply.
func (x *execution) removePlanFile(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		diagnostic(x.errOut, "Warning: could not remove temporary plan file:", err)
	}
}

// os/exec reports exit 2 instead of a concurrent stdout copy error.
type planOutput struct {
	dst io.Writer
	err error
}

func (w *planOutput) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	w.err = err
	return n, err
}

const createPrivate = os.O_CREATE | os.O_EXCL | os.O_WRONLY

// Reserve a plan or write its audit JSON without replacing an existing file.
func (x *execution) writePlanFile(path string, data []byte) error {
	f, err := os.OpenFile(path, createPrivate, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		x.removePlanFile(path)
	}
	return err
}

// Clean up only artifacts reserved by this invocation. A successful plan
// transfers ownership to the caller, including a detailed exit code of 2.
func (x *execution) createPlan(path string, opts planOptions) error {
	err := x.writePlanFile(path, nil)
	if err != nil {
		return err
	}
	cmd := []string{"plan", "-input=false", "-compact-warnings", "-out=" + path}
	var report *os.File
	var output planOutput
	dest := x.out
	if opts.export {
		report, err = os.OpenFile(strings.TrimSuffix(path, ".tfplan")+".txt", createPrivate, 0600)
		if err != nil {
			x.removePlanFile(path)
			return err
		}
		cmd = append(cmd, "-no-color")
		output.dst = io.MultiWriter(report, x.out)
		dest = &output
	}
	cmd = append(cmd, opts.plan...)
	err = x.tf(dest, append(cmd, "-detailed-exitcode")...)
	success := err == nil || ExitCode(err) == 2
	if report != nil {
		if writeErr := errors.Join(output.err, report.Close()); success && writeErr != nil {
			err = fmt.Errorf("write plan output: %w", writeErr)
			success = false
		}
	}
	if !success {
		x.removePlanFile(path)
		if report != nil {
			x.removePlanFile(report.Name())
		}
	}
	return err
}

func (x *execution) reviewPlan(saved, prefix, id string, gated bool) (*planaudit.Document, error) {
	var data bytes.Buffer
	if err := x.tf(&data, "show", "-json", saved); err != nil {
		return nil, err
	}
	plan, err := planaudit.Decode(bytes.NewReader(data.Bytes()))
	if err != nil {
		return nil, err
	}
	changes, _, err := plan.Analyze()
	if err != nil {
		return nil, err
	}
	x.event.Changes = &changes
	if x.app.PlanAudit.SaveJSON {
		path := filepath.Join(filepath.Dir(prefix), id+".plan.json")
		if err := x.writePlanFile(path, data.Bytes()); err != nil {
			if _, writeErr := fmt.Fprintln(x.errOut, "Unable to save audit JSON"); writeErr != nil {
				return nil, fmt.Errorf("write audit warning: %w", writeErr)
			}
		} else {
			x.event.PlanID = id
			x.wroteAudit = true
		}
	}
	review := prefix + ".review.html"
	if err = plan.LoadReviewConfig(x.app.Root); err != nil {
		return nil, err
	}
	if err = plan.SaveReviewed(review, id, x.u.Label(), &changes); err != nil {
		return nil, err
	}
	if x.event.PlanID == "" {
		x.event.ReviewID = id
	}
	x.wroteAudit = true
	if _, writeErr := fmt.Fprintln(x.errOut, "Plan review:", review); writeErr != nil {
		return nil, fmt.Errorf("write plan review path: %w", writeErr)
	}
	if gated {
		check := []string{"test", "-p", filepath.Join(x.dir, "policies")}
		if x.env["TF_CONFTEST_SKIP"] == "1" {
			if _, writeErr := fmt.Fprintln(x.errOut, "Warning: policy denials will not block this run"); writeErr != nil {
				return nil, fmt.Errorf("write policy warning: %w", writeErr)
			}
			check = append(check, "--no-fail")
		}
		if err := x.tool("conftest", bytes.NewReader(data.Bytes()), x.errOut, append(check, "-")...); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

func (x *execution) confirmPlan() ui.Decision {
	start := time.Now()
	defer func() { x.wait += time.Since(start) }()
	answer := make(chan ui.Decision, 1)
	go func() { answer <- ui.Confirm("Apply this saved plan?", x.batch) }()
	select {
	case <-x.interrupts:
		return ui.Cancel
	case decision := <-answer:
		return decision
	}
}
