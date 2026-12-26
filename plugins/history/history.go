package history

import (
	"cmp"
	_ "embed"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/web"
	"github.com/newbmiao/tfgo/plugins/planaudit"
	"github.com/newbmiao/tfgo/plugins/runlog"
)

//go:embed web/index.html
var page string

var view = template.Must(template.New("history").Parse(web.Layout(page)))

type object = map[string]any

type reportKey struct{ layer, stack, env, command, id string }

func parseReport(name string) (reportKey, bool) {
	m := planaudit.ReportName.FindStringSubmatch(name)
	if m == nil {
		return reportKey{}, false
	}
	// The filename ends with operation.timestamp.id.review.html.
	parts := strings.Split(name, ".")
	k := reportKey{layer: parts[0], stack: parts[1], command: m[1], id: m[2]}
	if k.layer == "infra" {
		k.env = parts[2]
	}
	return k, true
}

func reviewTime(a *core.App, path, id string) (time.Time, bool) {
	f, err := a.Regular(path)
	if err != nil {
		return time.Time{}, false
	}
	defer core.CloseReader(f)
	if !matchesReview(f, id) {
		return time.Time{}, false
	}
	st, err := f.Stat()
	if err != nil {
		return time.Time{}, false
	}
	return st.ModTime().In(a.Zone), true
}

// Zero days links only the selected rows. An unfiltered dashboard also
// lists standalone reports, including runs recorded with logging disabled.
func linkReports(a *core.App, rows []runlog.Row, live bool, days int) ([]object, error) {
	key := func(r runlog.Row) reportKey {
		return reportKey{r.Layer, r.Stack, r.Env, r.Command, cmp.Or(r.PlanID, r.ReviewID)}
	}
	links := map[reportKey]string{}
	for _, r := range rows {
		if k := key(r); k.id != "" {
			links[k] = ""
		}
	}
	reports := []object{}
	if days == 0 && len(links) == 0 {
		return reports, nil
	}
	oldest := a.DayStart(1 - days)
	for _, folder := range []string{planaudit.Folder, planaudit.Native} {
		entries, err := fs.ReadDir(a.FS(), strings.TrimSuffix(folder, "/"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, item := range entries {
			name := item.Name()
			k, ok := parseReport(name)
			if !ok {
				continue
			}
			_, matched := links[k]
			if !matched && days == 0 {
				continue
			}
			modified, ok := reviewTime(a, folder+name, k.id)
			if !ok || (!matched && modified.Before(oldest)) {
				continue
			}
			relative, err := filepath.Rel(web.DashboardDir, folder+name)
			if err != nil {
				return nil, err
			}
			href := filepath.ToSlash(relative)
			if live {
				href = "review/" + name
			}
			if matched {
				links[k] = href
			}
			reports = append(reports, object{"path": k.layer + "/" + k.stack, "env": cmp.Or(k.env, "base"), "op": k.command, "time": modified.Format(time.RFC3339), "href": href})
		}
	}
	slices.SortFunc(reports, func(a, b object) int { return strings.Compare(b["time"].(string), a["time"].(string)) })
	for i := range rows {
		rows[i].Review = links[key(rows[i])]
	}
	return reports, nil
}

func Events(a *core.App, rows []runlog.Row, live bool, days int) (map[string]any, error) {
	reports, err := linkReports(a, rows, live, days)
	if err != nil {
		return nil, err
	}
	runs := make([]object, 0, len(rows))
	for _, r := range rows {
		if r.Layer == "" {
			continue
		}
		run := object{
			"key":  r.RunID + "/" + r.Workspace() + "/" + r.Timestamp.Format(time.RFC3339Nano),
			"path": r.StackPath(), "env": cmp.Or(r.Env, "base"), "time": r.Timestamp.Format("01-02 15:04:05"),
			"result": r.Outcome, "op": r.Command, "source": r.Source, "total": r.Total(), "metrics": r.Metrics(),
			"actual": r.Execution.Summary(), "operations": r.Execution.Details(),
			"summary": r.Summary(), "details": strings.Join(r.Changes.Details(), " "), "href": r.Review, "planId": r.PlanID,
		}
		if r.Version >= 2 {
			run["ms"] = r.DurationMS.Total
		}
		runs = append(runs, run)
	}
	return object{"reports": reports, "runs": runs}, nil
}

var stringID = regexp.MustCompile(`<meta name="review-id" content="[a-f0-9]{12}">`)

func matchesReview(f *os.File, id string) bool {
	var header [1024]byte
	n, _ := f.ReadAt(header[:], 0)
	return string(stringID.Find(header[:n])) == `<meta name="review-id" content="`+id+`">`
}

func Render(w io.Writer, a *core.App, rows []runlog.Row, live bool) error {
	if _, err := linkReports(a, rows, live, 0); err != nil {
		return err
	}
	return view.Execute(w, struct {
		Rows  []runlog.Row
		Stamp string
		Live  bool
	}{rows, a.Now.Format(time.RFC3339), live})
}

// Only a matching generated HTML report can be linked. Never serve plan JSON.
func Review(w io.Writer, a *core.App, name string) error {
	key, ok := parseReport(name)
	if !ok {
		return os.ErrNotExist
	}
	for _, folder := range []string{planaudit.Native, planaudit.Folder} {
		f, err := a.Regular(folder + name)
		if err != nil {
			continue
		}
		defer core.CloseReader(f)
		if !matchesReview(f, key.id) {
			continue
		}
		_, err = io.Copy(w, f)
		return err
	}
	return os.ErrNotExist
}
