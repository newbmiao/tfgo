package ui

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/charmbracelet/x/term"
)

// Loading animates only slow operations on a terminal. The caller stops it
// before handing the terminal to another picker.
func Loading(out io.Writer) (io.Writer, func()) {
	f, ok := out.(*os.File)
	if !ok || !term.IsTerminal(f.Fd()) || os.Getenv("TERM") == "dumb" {
		return out, func() {}
	}
	s := &statusLine{out: out}
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		start := time.Now()
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; ; i++ {
			select {
			case <-done:
				s.clear()
				return
			case now := <-ticker.C:
				s.mu.Lock()
				if !s.partial {
					_, _ = fmt.Fprintf(out, "\r%c Loading… %.1fs", "|/-\\"[i%4], now.Sub(start).Seconds())
					s.shown = true
				}
				s.mu.Unlock()
			}
		}
	}()
	return s, func() { close(done); <-stopped }
}

type statusLine struct {
	out            io.Writer
	mu             sync.Mutex
	shown, partial bool
}

func (s *statusLine) clear() {
	if s.shown {
		_, _ = fmt.Fprint(s.out, "\r\033[K")
		s.shown = false
	}
}

// Preserve subprocess diagnostics, including writes split across a line.
func (s *statusLine) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clear()
	n, err := s.out.Write(p)
	if n > 0 {
		s.partial = p[n-1] != '\n'
	}
	return n, err
}
