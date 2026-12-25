package planaudit

import (
	"errors"
	"os"
	"regexp"
	"time"

	"github.com/newbmiao/tfgo/internal/core"
)

var ReportName = regexp.MustCompile(`^(?:base\.[\w-]+|infra\.[\w-]+\.[\w-]+)\.(plan|apply)\.\d{8}-\d{6}\.([a-f0-9]{12})\.review\.html$`)
var auditJSON = regexp.MustCompile(`^[a-f0-9]{12}\.plan\.json$`)

// Rotate only generated audit files. Explicit saved plans and text exports belong to the user.
func Rotate(a *core.App) error {
	dir, err := a.Root.Open(Native)
	if err != nil {
		return err
	}
	defer dir.Close()
	files, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	today := a.Now.In(a.Zone)
	cutoff := time.Date(today.Year(), today.Month(), today.Day()+1-a.RunLog.RetentionDays, 0, 0, 0, 0, a.Zone)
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
