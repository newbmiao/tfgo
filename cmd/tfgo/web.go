package main

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/internal/web"
	"github.com/newbmiao/tfgo/plugins/dashboard"
	"github.com/newbmiao/tfgo/plugins/history"
	"github.com/newbmiao/tfgo/plugins/runlog"
)

func site(a *core.App, v view, query string, explorer *dashboard.Explorer) web.Site {
	page := func(inventory bool) web.Page {
		return func(w io.Writer, live bool) error {
			// Use a per-request clock without mutating shared checkout state.
			app := *a
			app.Now = time.Now().In(a.Zone)
			rows, err := runlog.Read(&app, v.Days, query, v.Filter)
			if err != nil {
				return err
			}
			slices.Reverse(rows)
			if !inventory {
				return history.Render(w, &app, rows, live)
			}
			days := 0
			if query == "" && v.Filter == (runlog.Filter{}) {
				days = v.Days
			}
			events, err := history.Events(&app, rows, live, days)
			if err != nil {
				return err
			}
			if !live && days == a.RunLog.RetentionDays {
				if _, err := io.WriteString(w, defaultSnapshot); err != nil {
					return err
				}
			}
			return explorer.Render(w, &app, events, v.Days, live)
		}
	}
	return web.Site{Pages: map[string]web.Page{"index.html": page(true), "history.html": page(false)}, Review: func(w io.Writer, name string) error { return history.Review(w, a, name) }}
}

func showWeb(a *core.App, v view, query, name string, args []string, reviews bool, out io.Writer) error {
	if !a.ValidDays(v.Days) {
		return fmt.Errorf("days must be 1..%d", a.RunLog.RetentionDays)
	}
	explorer := new(dashboard.Explorer)
	pages := site(a, v, query, explorer)
	start := "history.html"
	if name == "dashboard" {
		start = "index.html"
	}
	if reviews {
		start += "#reviews"
	}
	if v.Serve {
		pages.Filter = func(file string, args []string) (web.Page, error) {
			filtered := view{Days: a.RunLog.RetentionDays}
			q, err := filtered.parse(args)
			if err != nil || !a.ValidDays(filtered.Days) {
				return nil, fmt.Errorf("invalid filters")
			}
			return site(a, filtered, q, explorer).Pages[file], nil
		}
		return pages.Serve(out, start)
	}
	if name == "dashboard" && !reviews && !v.Offline {
		address, err := web.Dashboard(a)
		if err != nil {
			return err
		}
		params := url.Values{}
		for _, arg := range args {
			if arg != "--no-open" && arg != "--web" {
				params.Add("arg", arg)
			}
		}
		if len(params) > 0 {
			address += "?" + params.Encode()
		}
		if _, err := fmt.Fprintln(out, address); err != nil {
			return err
		}
		if v.NoOpen {
			return nil
		}
		if err := openDashboard(address); err != nil {
			fmt.Fprintln(os.Stderr, "Open the printed URL manually:", err)
		}
		return nil
	}
	file, fragment, _ := strings.Cut(start, "#")
	path, err := web.Snapshot(a, file, pages.Pages[file])
	if err != nil {
		return err
	}
	if fragment != "" {
		path += "#" + fragment
	}
	_, err = fmt.Fprintln(out, path)
	return err
}

// Only refresh the default dashboard. Preserve explicitly filtered exports.
const defaultSnapshot = "<!-- tfgo default dashboard -->\n"

func refreshSnapshots(a *core.App) {
	f, err := a.Open(web.DashboardDir + "index.html")
	if err != nil {
		return
	}
	var header [len(defaultSnapshot)]byte
	_, err = io.ReadFull(f, header[:])
	core.CloseReader(f)
	if err != nil || string(header[:]) != defaultSnapshot {
		return
	}
	pages := site(a, view{Days: a.RunLog.RetentionDays}, "", new(dashboard.Explorer))
	if _, err = web.Snapshot(a, "index.html", pages.Pages["index.html"]); err != nil {
		fmt.Fprintln(os.Stderr, "Snapshot refresh failed:", err)
	}
}
