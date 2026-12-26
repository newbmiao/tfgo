package runlog

import (
	"fmt"
	"strings"
	"time"
)

func seconds(ms int64) string { return fmt.Sprintf("%.2fs", float64(ms)/1000) }

func (r Row) Total() string {
	if r.Version == 1 {
		total, _, _ := strings.Cut(r.Timing, " ")
		return strings.TrimPrefix(total, "total=")
	}
	return seconds(r.DurationMS.Total)
}

func (r Row) Metrics() string {
	if r.Version == 1 {
		return r.Timing
	}
	d := r.DurationMS
	parts := []string{"total=" + r.Total(), "tf=" + seconds(d.Terraform)}
	parts = d.appendPhases(parts)
	return strings.Join(parts, " ") + fmt.Sprintf(" exit=%d", r.ExitCode)
}

func (d Durations) appendPhases(parts []string) []string {
	for _, phase := range []struct {
		name string
		ms   *int64
	}{
		{"init", d.Init}, {"plan", d.Plan}, {"show", d.Show}, {"apply", d.Apply},
	} {
		if phase.ms != nil {
			parts = append(parts, phase.name+"="+seconds(*phase.ms))
		}
	}
	return parts
}

func (r Row) Summary() string {
	if r.Changes != nil {
		return r.Changes.Counts().Summary()
	}
	return r.legacyCounts.Summary()
}

func (r Row) StackPath() string { return r.Layer + "/" + r.Stack }

func (r Row) Workspace() string {
	if r.Layer == "" {
		return "tf"
	}
	return strings.TrimSuffix(r.StackPath()+"/"+r.Env, "/")
}

func (r Row) fields(layout, duration string) []string {
	command := strings.Join(append([]string{r.Command}, r.Args...), " ")
	return []string{r.Timestamp.Format(layout), r.Outcome, r.Workspace(), command, duration}
}

func (r Row) Text() string {
	total := r.Total()
	if phases := r.DurationMS.appendPhases(nil); len(phases) > 0 {
		total += " (" + strings.Join(phases, " ") + ")"
	}
	fields := r.fields("01-02 15:04:05", total)
	if counts := r.Summary(); counts != "" {
		fields = append(fields, counts)
	}
	if summary := r.Execution.Summary(); summary != "" {
		fields = append(fields, "Apply "+summary)
	}
	return strings.Join(append(fields, "["+r.Source+"]"), "  ")
}

func (r Row) Verbose() string {
	fields := append(r.fields(time.RFC3339, r.Metrics()), "["+r.Source+"]", "run="+r.RunID)
	if r.PlanID != "" {
		fields = append(fields, "planjson="+r.PlanID)
	}
	if counts := r.Summary(); counts != "" {
		fields = append(fields, strings.TrimSpace(counts+" "+strings.Join(r.Changes.Details(), " ")))
	}
	if len(r.Execution) > 0 {
		fields = append(fields, "Apply "+strings.Join(r.Execution.Details(), " · "))
	}
	return strings.Join(fields, "  ")
}
