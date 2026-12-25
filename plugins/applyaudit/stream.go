package applyaudit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/newbmiao/tfgo/internal/core"
	"github.com/newbmiao/tfgo/plugins/planaudit"
)

type event struct {
	Type    string
	Message string `json:"@message"`
	Hook    struct {
		Resource struct{ Addr string }
		Action   string
	}
	Diagnostic struct{ Detail string }
	Outputs    map[string]struct {
		Sensitive bool
		Value     json.RawMessage
	}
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
		if s.results[i].Status == unknown {
			s.results[i].Status = status
			return
		}
		if status != unknown {
			return
		}
	}
	s.index[op] = len(s.results)
	s.results = append(s.results, Result{core.Address(op.addr), op.action, status})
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

func (s *Stream) consume(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var e event
	if json.Unmarshal(line, &e) != nil || e.Type == "" {
		s.incomplete = true
		if !s.raw {
			if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
				fmt.Fprintln(s.out, "Incomplete Terraform event")
			} else {
				fmt.Fprintln(s.out, string(line))
			}
		}
		return
	}
	s.seen = true
	op := operation{e.Hook.Resource.Addr, e.Hook.Action}
	if action(op.action) && op.addr != "" {
		switch e.Type {
		case "apply_start", "apply_progress":
			s.record(op, unknown)
		case "apply_complete":
			s.record(op, success)
		case "apply_errored":
			s.record(op, failed)
		}
	}
	if s.raw || e.Type == "version" {
		return
	}
	if e.Message != "" {
		fmt.Fprintln(s.out, e.Message)
	}
	if e.Diagnostic.Detail != "" {
		fmt.Fprintln(s.out, e.Diagnostic.Detail)
	}
	for name, v := range e.Outputs {
		if v.Sensitive {
			fmt.Fprintln(s.out, name, "= <sensitive>")
		} else if len(v.Value) > 0 {
			fmt.Fprintln(s.out, name, "=", string(v.Value))
		}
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
	missing := notStarted
	if !s.seen || s.incomplete || exit == 0 || exit >= 128 {
		missing = unknown
	}
	for _, r := range plan.Resources {
		if _, ok := s.index[operation{r.Address, "replace"}]; ok {
			continue
		}
		for _, a := range r.Change.Actions {
			if !action(a) {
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
