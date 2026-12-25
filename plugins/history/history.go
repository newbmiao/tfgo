package history

import (
	_ "embed"
	"errors"
	"html/template"
	"io"
	"os"
	"path/filepath"

	"regexp"
	"slices"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/web"
	"github.com/newbmiao/tfgo/plugins/planaudit"
	"github.com/newbmiao/tfgo/plugins/runlog"
	"strings"
	"time"
)

//go:embed web/index.html
var page string

var view = template.Must(template.New("history").Parse(web.Layout(page)))

type object = map[string]any

// Zero days links only the selected rows. An unfiltered dashboard also
// lists standalone reports, including runs recorded with logging disabled.
func linkReports(a *core.App, rows []runlog.Row, live bool, days int) ([]object, error) {
	type reportKey struct{ workspace, command, id string }
	key := func(r runlog.Row) reportKey {
		id := r.PlanID
		if id == "" {
			id = r.ReviewID
		}
		return reportKey{r.Workspace(), r.Command, id}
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
	oldest := a.Now.AddDate(0, 0, 1-days).Format(time.DateOnly)
	for _, folder := range []string{planaudit.Folder, planaudit.Native} {
		dir, err := a.Root.Open(folder)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries, err := dir.ReadDir(-1)
		dir.Close()
		if err != nil {
			return nil, err
		}
		for _, item := range entries {
			name := item.Name()
			m := planaudit.ReportName.FindStringSubmatch(name)
			if m == nil {
				continue
			}
			// The filename ends with operation.timestamp.id.review.html.
			parts := strings.Split(name, ".")
			k := reportKey{strings.Join(parts[:len(parts)-5], "/"), m[1], m[2]}
			_, matched := links[k]
			if !matched && days == 0 {
				continue
			}
			f, err := a.Regular(folder + name)
			if err != nil {
				continue
			}
			header, _ := io.ReadAll(io.LimitReader(f, 1024))
			st, err := f.Stat()
			f.Close()
			if err != nil || stringID.FindString(string(header)) != `<meta name="review-id" content="`+m[2]+`">` {
				continue
			}
			if !matched && st.ModTime().In(a.Zone).Format(time.DateOnly) < oldest {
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
			env := "base"
			if parts[0] == "infra" {
				env = parts[2]
			}
			reports = append(reports, object{"path": parts[0] + "/" + parts[1], "env": env, "op": m[1], "time": st.ModTime().In(a.Zone).Format(time.RFC3339), "href": href})
		}
	}
	slices.SortFunc(reports, func(a, b object) int { return strings.Compare(b["time"].(string), a["time"].(string)) })
	for i := range rows {
		rows[i].Review = links[key(rows[i])]
	}
	return reports, nil
}

func Events(a *core.App, rows []runlog.Row, live bool, days int) (object, error) {
	reports, err := linkReports(a, rows, live, days)
	if err != nil {
		return nil, err
	}
	runs := make([]object, 0, len(rows))
	for _, r := range rows {
		if r.Layer == "" {
			continue
		}
		env := r.Env
		if env == "" {
			env = "base"
		}
		run := object{
			"key":  r.RunID + "/" + r.Workspace() + "/" + r.Timestamp.Format(time.RFC3339Nano),
			"path": r.Layer + "/" + r.Stack, "env": env, "time": r.Timestamp.Format("01-02 15:04:05"),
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
	m := planaudit.ReportName.FindStringSubmatch(name)
	if m == nil {
		return os.ErrNotExist
	}
	for _, folder := range []string{planaudit.Native, planaudit.Folder} {
		f, err := a.Regular(folder + name)
		if err != nil {
			continue
		}
		defer f.Close()
		header, _ := io.ReadAll(io.LimitReader(f, 1024))
		if stringID.FindString(string(header)) != `<meta name="review-id" content="`+m[2]+`">` {
			continue
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		return err
	}
	return os.ErrNotExist
}
