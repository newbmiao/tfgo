package planaudit

import (
	"fmt"
	"github.com/newbmiao/tfgo/internal/core"
	"io"
	"os"
	"slices"
)

type comparisons map[string]struct{ Fields []string }

const reviewFile = "tf/customize/review.yaml"

func (data *Document) LoadReviewConfig(root *os.Root) error {
	f, err := root.Open(reviewFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return data.readReviewConfig(f)
}

func (data *Document) readReviewConfig(r io.Reader) error {
	var cfg struct {
		Comparisons map[string]comparisons
	}
	if err := core.DecodeSettings(r, &cfg); err != nil {
		return fmt.Errorf("%s: %w", reviewFile, err)
	}
	for kind, lists := range cfg.Comparisons {
		if kind == "" || len(lists) == 0 {
			return fmt.Errorf("%s: missing comparison type or list", reviewFile)
		}
		for name, cmp := range lists {
			if name == "" || len(cmp.Fields) == 0 || slices.Contains(cmp.Fields, "") {
				return fmt.Errorf("%s: invalid comparison fields for %s.%s", reviewFile, kind, name)
			}
		}
	}

	data.comparisons = cfg.Comparisons
	return nil
}
