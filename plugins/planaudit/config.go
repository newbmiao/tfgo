package planaudit

import (
	"fmt"
	"os"
	"slices"

	"github.com/newbmiao/tfgo/internal/core"
)

type comparisons map[string]struct{ Fields []string }

const reviewFile = "tf/customize/review.yaml"

func (data *Document) LoadReviewConfig(root *os.Root) error {
	var cfg struct {
		Comparisons map[string]comparisons
	}
	if err := core.LoadOptionalSettings(root, reviewFile, &cfg); err != nil {
		return err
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
