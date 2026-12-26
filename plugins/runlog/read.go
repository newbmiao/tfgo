package runlog

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/newbmiao/tfgo/internal/audit"
	"github.com/newbmiao/tfgo/internal/core"
)

// Only read wrapper metadata. Console output and resource lists in text logs
// are never inputs to the audit projection.
func legacy(line string) []Event {
	fields := strings.SplitN(line, "  ", 5)
	if len(fields) != 5 {
		return nil
	}
	stamp, err := time.Parse(time.RFC3339, fields[0])
	if err != nil {
		return nil
	}
	run := fmt.Sprintf("%x", sha256.Sum256([]byte(line)))[:16]
	var result []Event
	for unit := range strings.SplitSeq(fields[2], " | ") {
		e := Event{Version: 1, RunID: run, Timestamp: stamp, Timing: fields[3], Outcome: fields[1], Source: strings.Trim(fields[4], "[]")}
		if status, rest, ok := strings.Cut(unit, ": "); ok {
			e.Outcome = status
			unit = rest
		}
		if before, after, ok := strings.Cut(unit, " planjson="); ok {
			unit = before
			e.PlanID, _, _ = strings.Cut(after, " ")
		}
		args := strings.Fields(unit)
		if len(args) < 2 || args[0] != "tf" {
			continue
		}
		args = args[1:]
		if len(args) >= 3 && (args[0] == "i" || args[0] == "b") {
			e.Layer, e.Stack = args[0], args[1]
			args = args[2:]
			if e.Layer == "i" {
				e.Env = args[0]
				args = args[1:]
			}
		}
		if len(args) == 0 {
			continue
		}
		e.Command, e.Args = args[0], args[1:]
		for s := range strings.SplitSeq(e.Stack, ",") {
			x := e
			x.Stack = s
			if x.sanitize() == nil {
				result = append(result, x)
			}
		}
	}
	return result
}

func readFile(a *core.App, path string, native bool, visit func(Row)) error {
	f, err := a.Regular(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer core.CloseReader(f)
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 8<<20)
	for scan.Scan() {
		if native {
			var row Row
			if err := json.Unmarshal(scan.Bytes(), &row.Event); err != nil {
				// v2 stored counts under the same keys as v3 address lists.
				var old struct {
					Event
					Counts audit.Counts `json:"changes"`
				}
				if json.Unmarshal(scan.Bytes(), &old) != nil || old.Version != 2 {
					continue
				}
				c := old.Counts
				if min(c.Create, c.Update, c.Delete, c.Replace) < 0 {
					continue
				}
				row = Row{Event: old.Event, legacyCounts: c}
			}
			if row.sanitize() == nil {
				visit(row)
			}
		} else {
			for _, e := range legacy(scan.Text()) {
				visit(Row{Event: e})
			}
		}
	}
	return scan.Err()
}

var milliseconds = regexp.MustCompile(`[0-9]+(?:[.][0-9]+)?ms`)

type Filter struct{ Stack, Environment, Resource string }

func Read(a *core.App, days int, query string, filter Filter) ([]Row, error) {
	if !a.ValidDays(days) {
		return nil, fmt.Errorf("days must be 1..%d", a.RunLog.RetentionDays)
	}
	first, end := a.DayStart(1-days), a.DayStart(1)

	query = strings.ToLower(query)
	resource := strings.ToLower(filter.Resource)
	var rows []Row
	visit := func(row Row) {
		e := &row.Event
		e.Timestamp = e.Timestamp.In(a.Zone)
		if e.Timestamp.Before(first) || !e.Timestamp.Before(end) || (filter.Stack != "" && !strings.EqualFold(filter.Stack, e.Stack)) || (filter.Environment != "" && !strings.EqualFold(filter.Environment, e.Env)) {
			return
		}
		if strings.Contains(e.Timing, "ms") {
			e.Timing = milliseconds.ReplaceAllStringFunc(e.Timing, func(value string) string {
				d, err := time.ParseDuration(value)
				if err != nil {
					return value
				}
				return fmt.Sprintf("%.2fs", d.Seconds())
			})
		}
		if resource != "" && !strings.Contains(strings.ToLower(strings.Join(append(row.Changes.Details(), row.Execution.Details()...), " ")), resource) {
			return
		}
		if query == "" || strings.Contains(strings.ToLower(row.Verbose()), query) {
			rows = append(rows, row)
		}
	}
	// Legacy files use UTC+8. Include adjacent dates when viewing another zone.
	oldZone := time.FixedZone("tf", 8*3600)
	oldStart := first.In(oldZone)
	oldStart = time.Date(oldStart.Year(), oldStart.Month(), oldStart.Day(), 0, 0, 0, 0, oldZone)
	for t := oldStart; t.Before(end); t = t.AddDate(0, 0, 1) {
		if err := readFile(a, "tmp/executions/tf/"+t.Format(time.DateOnly)+".log", false, visit); err != nil {
			return nil, err
		}
	}
	for n := days - 1; n >= 0; n-- {
		if err := readFile(a, Folder+a.Now.AddDate(0, 0, -n).Format(time.DateOnly)+".jsonl", true, visit); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Timestamp.Before(rows[j].Timestamp) })
	return rows, nil
}
