package web

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
)

// Treat cached URLs as untrusted. Never send the private path through a proxy
// or follow a redirect to a different service.
var dashboardURL = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]{1,5}/[A-Za-z0-9]{26}/index\.html$`)

func active(address string) bool {
	if !dashboardURL.MatchString(address) {
		return false
	}
	client := http.Client{
		Timeout:       time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(strings.TrimSuffix(address, "index.html") + "ping")
	if err != nil {
		return false
	}
	_ = resp.Body.Close() // Only the response headers are used.
	return resp.StatusCode == http.StatusNoContent && resp.Header.Get("X-Tfgo") == "dashboard"
}

func Dashboard(a *core.App) (string, error) {
	return reuse(a, func() (string, error) { return start([]string{"--root", a.Name(), "dashboard", "--serve"}) })
}

// Serialize discovery and startup only. The OS releases the lock on crash.
func reuse(a *core.App, launch func() (string, error)) (string, error) {
	if err := a.Prepare("dashboard"); err != nil {
		return "", err
	}
	const dir = DashboardDir
	lock, err := a.OpenFile(dir+".lock", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if os.IsExist(err) {
		lock, err = a.OpenFile(dir+".lock", os.O_RDWR, 0)
	}
	if err != nil {
		return "", err
	}
	defer lock.Close() //nolint:errcheck // Lock handle only, no data written.
	if err = exclusive(lock); err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(a.Name())
	if err != nil {
		return "", err
	}
	// A copied checkout must not reconnect to its source.
	id := sha256.Sum256([]byte(root))
	key := fmt.Sprintf(".session-%x", id[:8])
	// The running server embeds its UI. A newer binary needs a fresh server.
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	build, err := os.Stat(exe)
	if err != nil {
		return "", err
	}
	if st, err := a.Lstat(dir + key); err == nil && st.Mode().IsRegular() && st.Size() < 128 && !st.ModTime().Before(build.ModTime()) {
		if data, err := a.ReadFile(dir + key); err == nil && active(string(data)) {
			return string(data), nil
		}
	}
	address, err := launch()
	if err != nil {
		return "", err
	}
	_, err = Snapshot(a, key, func(w io.Writer, _ bool) error { _, err := io.WriteString(w, address); return err })
	return address, err
}
