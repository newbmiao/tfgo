package web

import (
	"crypto/rand"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
)

func TestPrivatePages(t *testing.T) {
	site := Site{Pages: map[string]Page{"index.html": func(w io.Writer, live bool) error {
		if !live {
			t.Fatal("offline render")
		}
		_, err := io.WriteString(w, "live")
		return err
	}}}
	handler := site.handler("localhost", "/session/")
	for _, tc := range []struct {
		method, host, path, origin string
		status                     int
	}{
		{"GET", "localhost", "/session/index.html", "", 200},
		{"POST", "localhost", "/session/index.html", "", 404},
		{"GET", "other", "/session/index.html", "", 404},
		{"GET", "localhost", "/session/index.html", "cross-site", 404},
		{"GET", "localhost", "/index.html", "", 404},
		{"GET", "localhost", "/session/terraform.tfstate", "", 404},
	} {
		r := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, nil)
		r.Header.Set("Sec-Fetch-Site", tc.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" || (w.Body.String() == "live") != (tc.status == 200) {
			t.Errorf("%+v returned %d", tc, w.Code)
		}
	}
}

func TestDashboardIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Site{}
		var expired atomic.Bool
		timer := s.expire(func() { expired.Store(true) })
		defer timer.Stop()
		handler := s.handler("localhost", "/session/")
		time.Sleep(14 * time.Minute)
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://localhost/session/ping", nil))
		time.Sleep(14 * time.Minute)
		synctest.Wait()
		if expired.Load() {
			t.Fatal("valid request did not renew session")
		}
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://localhost/other/ping", nil))
		time.Sleep(time.Minute)
		synctest.Wait()
		if !expired.Load() {
			t.Fatal("session survived 15 idle minutes")
		}
	})
}

func TestReuseDashboard(t *testing.T) {
	checkout := func() *core.App {
		a, err := core.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { a.Close() })
		return a
	}
	first, other := checkout(), checkout()
	var starts atomic.Int32
	launch := func() (string, error) {
		starts.Add(1)
		srv := httptest.NewUnstartedServer(nil)
		prefix := "/" + rand.Text() + "/"
		srv.Config.Handler = Site{}.handler(srv.Listener.Addr().String(), prefix)
		srv.Start()
		t.Cleanup(srv.Close)
		return srv.URL + prefix + "index.html", nil
	}
	const count = 6
	addresses := make(chan string, count)
	for range count {
		go func() {
			addr, err := reuse(first, launch)
			if err != nil {
				t.Error(err)
			}
			addresses <- addr
		}()
	}
	address := <-addresses
	for range count - 1 {
		if <-addresses != address {
			t.Error("different concurrent URLs")
		}
	}
	if starts.Load() != 1 {
		t.Fatal("duplicate service", starts.Load())
	}
	// A live server from a previous build still responds to ping.
	files, err := filepath.Glob(filepath.Join(first.Name(), "tf/tmp/dashboard/.session-*"))
	if err != nil || len(files) != 1 {
		t.Fatal("expected one cached session", err)
	}
	old := time.Unix(1, 0)
	if err := os.Chtimes(files[0], old, old); err != nil {
		t.Fatal(err)
	}
	if got, err := reuse(first, launch); err != nil || got == address || !active(got) {
		t.Fatal("reused an outdated server", err)
	}
	if got, err := reuse(other, launch); err != nil || got == address {
		t.Fatal("project isolation", err)
	}
	if active("https://example.invalid/index.html") {
		t.Fatal("accepted external endpoint")
	}
	// An unreachable or stale session must not be returned.
	stale := checkout()
	closed := httptest.NewServer(nil)
	closed.Close()
	_, err = reuse(stale, func() (string, error) { return closed.URL + "/" + rand.Text() + "/index.html", nil })
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reuse(stale, launch); err != nil || !active(got) {
		t.Fatal("stale session not replaced", err)
	}
}
