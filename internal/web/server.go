package web

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
)

// No filesystem routes. A fresh random URL grants read access only to these views.
type Site struct {
	Pages    map[string]Page
	Filter   func(string, []string) (Page, error)
	activity func()
	Review   func(io.Writer, string) error
}

func (s Site) handler(host, prefix string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if r.Method != http.MethodGet || r.Host != host || !strings.HasPrefix(r.URL.Path, prefix) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, prefix)
		var b bytes.Buffer
		var err error
		switch {
		case name == "ping":
			if s.activity != nil {
				s.activity()
			}
			h.Set("X-Tfgo", "dashboard")
			w.WriteHeader(http.StatusNoContent)
			return
		case s.Pages[name] != nil:
			page := s.Pages[name]
			if args := r.URL.Query()["arg"]; len(args) > 0 && s.Filter != nil {
				page, err = s.Filter(name, args)
				if err != nil {
					http.Error(w, "Invalid filters", http.StatusBadRequest)
					return
				}
			}
			err = page(&b, true)
		case strings.HasPrefix(name, "review/") && s.Review != nil:
			err = s.Review(&b, strings.TrimPrefix(name, "review/"))
		default:
			http.NotFound(w, r)
			return
		}
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Unable to read local data. Check the checkout and retry.", http.StatusInternalServerError)
			return
		}
		if s.activity != nil {
			s.activity()
		}
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b.Bytes())
	})
}

func (s *Site) expire(shutdown func()) *time.Timer {
	const idle = 15 * time.Minute
	timer := time.AfterFunc(idle, shutdown)
	s.activity = func() { timer.Reset(idle) }
	return timer
}

func (s Site) Serve(out io.Writer, start string) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	host, prefix := ln.Addr().String(), "/"+rand.Text()+"/"
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second}
	timer := s.expire(func() { _ = srv.Close() })
	defer timer.Stop()
	srv.Handler = s.handler(host, prefix)
	if _, err = fmt.Fprintln(out, "http://"+host+prefix+start); err != nil {
		return errors.Join(err, ln.Close())
	}
	if err = srv.Serve(ln); errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// start returns the address only once the read-only child has bound its listener.
func start(args []string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(exe, args...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	defer core.CloseReader(pipe)
	if err = cmd.Start(); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(pipe).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "http://127.0.0.1:") {
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return "", fmt.Errorf("stop dashboard: %w", err)
		}
		_ = cmd.Wait() // A killed child normally exits with an error.
		return "", errors.New("could not start dashboard; run with --serve for diagnostics")
	}
	if err := cmd.Process.Release(); err != nil {
		return "", fmt.Errorf("release dashboard process: %w", err)
	}
	return strings.TrimSpace(line), nil
}
