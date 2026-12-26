package core

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CloseReader releases read-only inputs. Writers must check Close for delayed errors.
func CloseReader(r io.ReadCloser) { _ = r.Close() }

// WriteAtomic replaces a private file only after a complete, successful write.
func WriteAtomic(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tfgo-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) //nolint:errcheck // Already gone after a successful rename.
	if err := errors.Join(write(f), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Never rotate or write through a redirected output directory.
func (a *App) Prepare(dir string) error {
	return a.prepareDir(RuntimeDir + "/" + dir)
}

func (a *App) prepareDir(dir string) error {
	var path string
	for part := range strings.SplitSeq(dir, "/") {
		path = filepath.Join(path, part)
		st, err := a.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			if err = a.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			st, err = a.Lstat(path)
		}
		if err != nil || !st.IsDir() {
			return fmt.Errorf("unsafe directory %s", path)
		}
	}
	return nil
}

// AppendLog writes one private daily log record and expires older daily files.
func (a *App) AppendLog(dir, ext string, now time.Time, days int, data []byte) error {
	dir = strings.TrimSuffix(dir, "/")
	if err := a.prepareDir(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, now.Format(time.DateOnly)+ext)
	st, err := a.Lstat(path)
	if err == nil && !st.Mode().IsRegular() {
		return errors.New("unsafe log path")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := a.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	// Plain-text OPS logs rotate on the first write of each day.
	if ext == ".log" && st != nil {
		return nil
	}

	entries, err := fs.ReadDir(a.FS(), dir)
	if err != nil {
		return err
	}
	oldest := now.AddDate(0, 0, 1-days).Format(time.DateOnly)
	for _, entry := range entries {
		day, ok := strings.CutSuffix(entry.Name(), ext)
		if !ok || day >= oldest || !entry.Type().IsRegular() {
			continue
		}
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			continue
		}
		if err := a.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
