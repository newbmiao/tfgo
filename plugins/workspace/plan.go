package workspace

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/newbmiao/tfgo/internal/ui"
	"github.com/newbmiao/tfgo/plugins/applyaudit"
	"github.com/newbmiao/tfgo/plugins/planaudit"
)

func digest(path string) ([32]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return [32]byte{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return [32]byte{}, err
	}
	return [32]byte(h.Sum(nil)), nil
}

// Saved plans have fixed scope. Reject planning options before init.
func validateSavedApply(flags []string) error {
	for i := 0; i < len(flags); i++ {
		key, _, inline := strings.Cut(flags[i], "=")
		if strings.HasPrefix(key, "--") {
			key = key[1:]
		}
		switch key {
		case "-parallelism", "-lock-timeout":
			if !inline {
				i++
				if i >= len(flags) || strings.HasPrefix(flags[i], "-") {
					return errors.New("missing saved plan flag value")
				}
			}
		case "-json", "-no-color", "-input", "-lock", "-compact-warnings":
		default:
			return errors.New("saved plans have fixed scope; remove unsupported options or create a new plan")
		}
	}
	return nil
}

func (x *execution) plan(op string, flags []string, saved string) error {
	policies, err := filepath.Glob(filepath.Join(x.dir, "policies", "*.rego"))
	if err != nil {
		return err
	}
	gated := len(policies) > 0 && x.env["TF_CONFTEST_AUTO"] != "0"
	if err = x.app.Prepare("plans"); err != nil {
		return err
	}
	root := filepath.Join(x.app.Name(), planaudit.Native)
	id := planaudit.ID()
	stem := fmt.Sprintf("%s.%s.%s.%s", x.u.Label(), op, time.Now().In(x.app.Zone).Format("20060102-150405"), id)
	prefix := filepath.Join(root, stem)
	var output string
	var args, applyFlags []string
	explicit := false
	detailed := slices.Contains(flags, "-detailed-exitcode")
	if saved != "" {
		applyFlags = flags
		flags = nil
	}
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		key, value, eq := strings.Cut(f, "=")
		switch key {
		case "-detailed-exitcode", "--detailed-exitcode":
			if !eq {
				continue
			} // Added once at the end of the internal plan command.
		case "--save-plan", "-out":
			if output != "" || saved != "" || key == "-out" && op != "plan" {
				return errors.New("conflicting plan outputs")
			}
			if key == "-out" && !eq {
				i++
				if i >= len(flags) {
					return errors.New("missing -out path")
				}
				value = flags[i]
			} else if key == "--save-plan" && !eq {
				value = prefix + ".tfplan"
			}
			if value == "" {
				return errors.New("empty plan path")
			}
			if key == "-out" && !filepath.IsAbs(value) {
				value = filepath.Join(x.dir, value)
			}
			output, err = filepath.Abs(value)
			if err != nil {
				return err
			}
			explicit = key == "--save-plan"
			continue
		case "-parallelism", "-lock-timeout":
			applyFlags = append(applyFlags, f)
			if !eq {
				if i+1 >= len(flags) {
					return errors.New("missing flag value")
				}
				applyFlags = append(applyFlags, flags[i+1])
			}
		case "-json", "-no-color":
			applyFlags = append(applyFlags, f)
		case "-auto-approve", "--auto-approve":
			if op == "apply" {
				continue
			}
		}
		args = append(args, f)
	}
	if explicit && detailed {
		return errors.New("cannot combine --save-plan and -detailed-exitcode")
	}
	if saved == "" && output == "" && !x.app.PlanAudit.SaveJSON && !gated {
		cmd := []string{op, "-compact-warnings"}
		if op == "plan" {
			cmd = []string{op, "-input=false", "-compact-warnings"}
		}
		// Native interactive apply owns its prompt. Never force a JSON UI here.
		err = x.tf(x.out, append(cmd, flags...)...)
		switch {
		case op == "apply" && err == nil:
			x.event.Outcome = "APPLIED"
		case detailed && ExitCode(err) == 2:
			x.event.Outcome = "CHANGES"
		case detailed && err == nil:
			x.event.Outcome = "NO_CHANGE"
		}
		return err
	}
	var planErr error
	if saved == "" {
		if output == "" {
			output = prefix + ".tfplan"
			defer os.Remove(output)
		}
		f, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		f.Close()
		cmd := []string{"plan", "-input=false", "-compact-warnings", "-out=" + output}
		if explicit {
			cmd = append(cmd, "-no-color")
		}
		dest := x.out
		if explicit {
			report, err := os.OpenFile(strings.TrimSuffix(output, ".tfplan")+".txt", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			defer report.Close()
			dest = io.MultiWriter(report, x.out)
		}
		cmd = append(cmd, args...)
		planErr = x.tf(dest, append(cmd, "-detailed-exitcode")...)
		if planErr != nil && ExitCode(planErr) != 2 {
			return planErr
		}
		saved = output
		if output != prefix+".tfplan" || explicit {
			fmt.Fprintln(x.errOut, "Saved plan file:", saved)
		}
		if planErr == nil {
			x.event.Outcome = "NO_CHANGE"
			return nil
		}
	}
	before, err := digest(saved)
	if err != nil {
		return err
	}
	var data bytes.Buffer
	if err = x.tf(&data, "show", "-json", saved); err != nil {
		return err
	}
	plan, err := planaudit.Decode(bytes.NewReader(data.Bytes()))
	if err != nil {
		return err
	}
	changes, _, err := plan.Analyze()
	if err != nil {
		return err
	}
	x.event.Changes = &changes
	if x.app.PlanAudit.SaveJSON {
		f, err := os.OpenFile(filepath.Join(root, id+".plan.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			_, err = f.Write(data.Bytes())
			closed := f.Close()
			if err == nil {
				err = closed
			}
		}
		if err != nil {
			fmt.Fprintln(x.errOut, "Unable to save audit JSON")
		} else {
			x.event.PlanID = id
			x.wroteAudit = true
		}
	}
	review := prefix + ".review.html"
	if err = plan.LoadReviewConfig(x.app.Root); err != nil {
		return err
	}
	if err = plan.Save(review, id, x.u.Label()); err != nil {
		return err
	}
	if x.event.PlanID == "" {
		x.event.ReviewID = id
	}
	x.wroteAudit = true
	fmt.Fprintln(x.errOut, "Plan review:", review)
	if gated {
		check := []string{"test", "-p", filepath.Join(x.dir, "policies")}
		if x.env["TF_CONFTEST_SKIP"] == "1" {
			fmt.Fprintln(x.errOut, "Warning: policy denials will not block this run")
			check = append(check, "--no-fail")
		}
		if err := x.tool("conftest", bytes.NewReader(data.Bytes()), x.errOut, append(check, "-")...); err != nil {
			return err
		}
	}
	if op == "plan" {
		x.event.Outcome = "CHANGES"
		if detailed {
			return planErr
		}
		return nil
	}
	if output != "" {
		start := time.Now()
		answer := make(chan ui.Decision, 1)
		go func() { answer <- ui.Confirm("Apply this saved plan?", x.batch) }()
		var decision ui.Decision
		select {
		case <-x.interrupts:
			x.wait += time.Since(start)
			return errInterrupted
		case decision = <-answer:
		}
		x.wait += time.Since(start)
		switch decision {
		case ui.Skip:
			x.event.Outcome = "SKIPPED"
			return nil
		case ui.Cancel:
			x.event.Outcome = "CANCELLED"
			return errInterrupted
		}
	}
	after, err := digest(saved)
	if err != nil || before != after {
		return errors.New("saved plan changed during review")
	}
	cmd := append([]string{"apply", "-compact-warnings"}, applyFlags...)
	if err = x.apply(append(cmd, saved), plan); err != nil {
		return err
	}
	x.event.Outcome = "APPLIED"
	return nil
}

// Use Terraform’s JSON UI only for a reviewed saved plan.
func (x *execution) apply(cmd []string, plan *planaudit.Document) error {
	if !x.app.RunLog.Enabled {
		return x.tf(x.out, cmd...)
	}
	raw := slices.ContainsFunc(cmd, func(arg string) bool {
		return arg == "-json" || arg == "--json" || arg == "-json=true" || arg == "--json=true"
	})
	if !raw {
		cmd = slices.Insert(cmd, 1, "-json")
	}
	stream := applyaudit.New(x.out, raw)
	err := x.tf(stream, cmd...)
	x.event.Execution = stream.Finish(plan, ExitCode(err))
	return err
}
