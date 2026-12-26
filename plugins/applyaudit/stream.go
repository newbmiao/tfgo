package applyaudit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/newbmiao/tfgo/internal/audit"
	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/planaudit"
)

type event struct {
	Type    string
	Message string `json:"@message"`
	Level   string `json:"@level"`
	Hook    struct {
		Resource struct{ Addr string }
		Action   string
	}
	Diagnostic struct{ Detail string }
}

type operation struct{ addr, action string }

type Stream struct {
	out              io.Writer
	raw              bool
	pending          []byte
	index            map[operation]int
	results          Results
	seen, incomplete bool
}

func New(out io.Writer, raw bool) *Stream {
	return &Stream{out: out, raw: raw, index: make(map[operation]int)}
}

// Keep exact instance keys in memory only. Concurrent operations may interleave.
func (s *Stream) record(op operation, status string) {
	if i, ok := s.index[op]; ok {
		if s.results[i].Status == audit.Unknown {
			s.results[i].Status = status
			return
		}
		if status != audit.Unknown {
			return
		}
	}
	s.index[op] = len(s.results)
	s.results = append(s.results, Result{Address: core.Address(op.addr), Action: op.action, Status: status})
}

// Write accepts arbitrary chunks from os/exec. Never stop draining on malformed JSON.
func (s *Stream) Write(p []byte) (int, error) {
	n := len(p)
	if s.raw {
		if _, err := s.out.Write(p); err != nil {
			return 0, err
		}
	}
	for len(p) > 0 {
		line, rest, ok := bytes.Cut(p, []byte{'\n'})
		if !ok {
			s.pending = append(s.pending, line...)
			break
		}
		if len(s.pending) > 0 {
			line = append(s.pending, line...)
			s.pending = nil
		}
		s.consume(line)
		p = rest
	}
	return n, nil
}

// Human diagnostics are best effort. Keep consuming events for the audit even if the terminal closes.
func (s *Stream) consume(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var e event
	if json.Unmarshal(line, &e) != nil || e.Type == "" {
		s.incomplete = true
		if !s.raw {
			if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
				_, _ = fmt.Fprintln(s.out, "Incomplete Terraform event")
			} else {
				_, _ = fmt.Fprintln(s.out, string(line))
			}
		}
		return
	}
	s.seen = true
	op := operation{e.Hook.Resource.Addr, e.Hook.Action}
	if audit.ValidAction(op.action) && op.addr != "" {
		switch e.Type {
		case "apply_start", "apply_progress":
			s.record(op, audit.Unknown)
		case "apply_complete":
			s.record(op, audit.Success)
		case "apply_errored":
			s.record(op, audit.Failed)
		}
	}
	if s.raw || e.Type == "outputs" {
		return
	}
	if e.Type != "change_summary" && e.Type != "diagnostic" && e.Level != "warn" && e.Level != "error" {
		return
	}
	if e.Message != "" {
		_, _ = fmt.Fprintln(s.out, e.Message)
	}
	if e.Diagnostic.Detail != "" {
		_, _ = fmt.Fprintln(s.out, e.Diagnostic.Detail)
	}
}

// A replacement may emit separate create/delete events, in either order.
func (s *Stream) Finish(plan *planaudit.Document, exit int) Results {
	if len(s.pending) > 0 {
		s.consume(s.pending)
		s.pending = nil
	}
	if plan == nil {
		return s.results
	}
	missing := audit.NotStarted
	if !s.seen || s.incomplete || exit == 0 || exit >= 128 {
		missing = audit.Unknown
	}
	for _, r := range plan.Resources {
		if _, ok := s.index[operation{r.Address, "replace"}]; ok {
			continue
		}
		for _, a := range r.Change.Actions {
			if !audit.ValidAction(a) {
				continue
			}
			op := operation{r.Address, a}
			if _, ok := s.index[op]; !ok {
				s.record(op, missing)
			}
		}
	}
	return s.results
}
