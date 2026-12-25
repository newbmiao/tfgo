// Package applyaudit records Terraform operation events without provider values.
package applyaudit

import (
	"fmt"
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
	success    = "SUCCESS"
	failed     = "FAILED"
	unknown    = "UNKNOWN"
	notStarted = "NOT_STARTED"
)

func action(s string) bool {
	switch s {
	case "create", "update", "delete", "replace":
		return true
	}
	return false
}

func (rs Results) Sanitize() error {
	for i, r := range rs {
		if !action(r.Action) {
			return fmt.Errorf("invalid apply action")
		}
		switch r.Status {
		case success, failed, unknown, notStarted:
		default:
			return fmt.Errorf("invalid apply status")
		}
		rs[i].Address = core.Address(r.Address)
	}
	return nil
}

func (rs Results) Succeeded() bool {
	for _, r := range rs {
		if r.Status == success {
			return true
		}
	}
	return false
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
	for i, s := range []string{success, failed, unknown, notStarted} {
		if n := counts[s]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", []string{"✓", "✗", "?", "○"}[i], n))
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
