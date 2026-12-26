package planaudit

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"github.com/newbmiao/tfgo/internal/core"
)

var ReportName = regexp.MustCompile(`^(?:base\.[\w-]+|infra\.[\w-]+\.[\w-]+)\.(plan|apply)\.\d{8}-\d{6}\.([a-f0-9]{12})\.review\.html$`)
var auditJSON = regexp.MustCompile(`^[a-f0-9]{12}\.plan\.json$`)

// Rotate only generated audit files. Explicit saved plans and text exports belong to the user.
func Rotate(a *core.App) error {
	files, err := fs.ReadDir(a.FS(), strings.TrimSuffix(Native, "/"))
	if err != nil {
		return err
	}
	cutoff := a.DayStart(1 - a.RunLog.RetentionDays)
	for _, entry := range files {
		name := entry.Name()
		if !entry.Type().IsRegular() || (!auditJSON.MatchString(name) && !ReportName.MatchString(name)) {
			continue
		}
		st, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if st.ModTime().Before(cutoff) {
			if err := a.Remove(Native + name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
