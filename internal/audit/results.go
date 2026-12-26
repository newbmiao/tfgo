package audit

import (
	"fmt"
	"slices"
	"strings"

	"github.com/newbmiao/tfgo/internal/core"
)

type Result struct {
	Address string `json:"address"`
	Action  string `json:"action"`
	Status  string `json:"status"`
}
type Results []Result

const (
	Success    = "SUCCESS"
	Failed     = "FAILED"
	Unknown    = "UNKNOWN"
	NotStarted = "NOT_STARTED"
)

func ValidAction(s string) bool {
	return slices.Contains([]string{"create", "update", "delete", "replace"}, s)
}

func (rs Results) Sanitize() error {
	for i, r := range rs {
		if !ValidAction(r.Action) {
			return fmt.Errorf("invalid apply action")
		}
		switch r.Status {
		case Success, Failed, Unknown, NotStarted:
		default:
			return fmt.Errorf("invalid apply status")
		}
		rs[i].Address = core.Address(r.Address)
	}
	return nil
}

func (rs Results) Succeeded() bool {
	return slices.ContainsFunc(rs, func(r Result) bool { return r.Status == Success })
}

func (rs Results) Summary() string {
	if len(rs) == 0 {
		return ""
	}
	counts := map[string]int{}
	for _, r := range rs {
		counts[r.Status]++
	}
	var parts []string
	for _, item := range []struct{ status, symbol string }{
		{Success, "✓"}, {Failed, "✗"}, {Unknown, "?"}, {NotStarted, "○"},
	} {
		if n := counts[item.status]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", item.symbol, n))
		}
	}
	return strings.Join(parts, " ")
}

func (rs Results) Details() []string {
	var lines []string
	for _, r := range rs {
		lines = append(lines, r.Status+" "+r.Action+" "+r.Address)
	}
	return lines
}
