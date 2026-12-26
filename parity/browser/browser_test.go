package browser

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	cdpruntime "github.com/chromedp/cdproto/runtime"
	cd "github.com/chromedp/chromedp"
)

type browser struct {
	*testing.T
	ctx       context.Context
	root, bin string
}

func TestBrowser(t *testing.T) {
	t.Setenv("RUN_LOG", "1")
	t.Setenv("TF_FEATURE_PLAN_JSON", "1")
	root := t.TempDir()
	bin := os.Getenv("TFGO_PARITY_BIN")
	if bin == "" {
		bin = filepath.Join(root, "tfgo")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./cmd/tfgo")
		build.Dir = "../.."
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %v %s", err, out)
		}
	}
	parent := t.Context()
	if path := os.Getenv("TFGO_TEST_CHROME"); path != "" {
		opts := append(slices.Clone(cd.DefaultExecAllocatorOptions[:]), cd.ExecPath(path))
		var cancel context.CancelFunc
		parent, cancel = cd.NewExecAllocator(parent, opts...)
		defer cancel()
	}
	ctx, cancel := cd.NewContext(parent)
	defer cancel()
	b := browser{t, ctx, root, bin}
	b.must(cd.Listen(ctx, func(ev any) {
		if e, ok := ev.(*cdpruntime.EventExceptionThrown); ok {
			t.Errorf("page error: %v", e.ExceptionDetails)
		}
	}))
	b.dependencies()
	b.changes()
	b.reports()
}

func (b browser) must(err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

func (b browser) write(path, data string) {
	b.Helper()
	path = filepath.Join(b.root, path)
	b.must(os.MkdirAll(filepath.Dir(path), 0700))
	b.must(os.WriteFile(path, []byte(data), 0600))
}

func (b browser) command(args ...string) *exec.Cmd {
	return exec.CommandContext(b.Context(), b.bin, append([]string{"--root", b.root}, args...)...)
}

func (b browser) run(input string, args ...string) string {
	b.Helper()
	cmd := b.command(args...)
	cmd.Stdin = strings.NewReader(input)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	b.must(err)
	return strings.TrimSpace(string(out))
}

// Own the server process so cleanup works without platform-specific signals.
// Register its URL for the same discovery path used by dashboard --no-open.
func (b browser) serve() string {
	ctx, cancel := context.WithTimeout(b.Context(), time.Minute)
	b.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, b.bin, "--root", b.root, "dashboard", "--serve")
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	b.must(err)
	b.must(cmd.Start())
	b.Cleanup(func() { cancel(); _ = cmd.Wait() })
	line, err := bufio.NewReader(pipe).ReadString('\n')
	b.must(err)
	address := strings.TrimSpace(line)
	root, err := filepath.EvalSymlinks(b.root)
	b.must(err)
	id := sha256.Sum256([]byte(root))
	b.write(fmt.Sprintf("tf/tmp/dashboard/.session-%x", id[:8]), address)
	return address
}

func (b browser) do(a cd.Action[cd.Void]) {
	b.Helper()
	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
	defer cancel()
	b.must(cd.Do(ctx, a))
}

func (b browser) open(path string) {
	b.Helper()
	if filepath.IsAbs(path) {
		path = (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String()
	}
	b.do(cd.Navigate(path))
}

func (b browser) click(sel string) {
	b.Helper()
	b.do(cd.Click(cd.CSS(sel)))
}

func (b browser) fill(sel, value string) {
	b.Helper()
	b.do(cd.Evaluate[cd.Void](fmt.Sprintf(`{
 const el=document.querySelector(%q);
 el.value=%q;
 el.dispatchEvent(new Event(el.matches("select")?"change":"input",{bubbles:true}));
 }`, sel, value)))
}

func (b browser) check(expr string) {
	b.Helper()
	if err := cd.Do(b.ctx, cd.Poll[cd.Void](expr, cd.WithPollingTimeout(4*time.Second))); err != nil {
		b.Fatalf("%s: %v", expr, err)
	}
}

func (b browser) count(sel string, n int) {
	b.Helper()
	b.check(fmt.Sprintf("document.querySelectorAll(%q).length===%d", sel, n))
}

func visible(sel string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(%q)).filter(el=>el.checkVisibility())`, sel)
}

func (b browser) shown(sel string, n int) {
	b.Helper()
	b.check(fmt.Sprintf("%s.length===%d", visible(sel), n))
}

func (b browser) contains(sel, part string) {
	b.Helper()
	b.check(fmt.Sprintf("document.querySelector(%q).textContent.includes(%q)", sel, part))
}

func (b browser) masked() {
	b.Helper()
	b.check(`!document.documentElement.outerHTML.includes("PRIVATE")`)
}

func (b browser) layout(sel string) {
	b.Helper()
	for _, width := range []int64{1280, 960, 390} {
		b.do(cd.EmulateViewport(width, 800))
		b.check(fmt.Sprintf(`document.documentElement.scrollWidth <= innerWidth && [...document.querySelectorAll(%q)].every(el=>el.scrollWidth<=el.clientWidth+1)`, sel))
	}
	b.do(cd.EmulateViewport(1280, 800))
}
