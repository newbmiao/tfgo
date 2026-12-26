package planaudit

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/newbmiao/tfgo/internal/audit"
	"github.com/newbmiao/tfgo/internal/core"
)

const Folder = "tmp/terraform-plans/"
const Native = core.RuntimeDir + "/plans/"

type Changes = audit.Changes
type Counts = audit.Counts

type diff struct {
	Actions       []string
	Before, After any
	OldMask       any `json:"before_sensitive"`
	NewMask       any `json:"after_sensitive"`
	Unknown       any `json:"after_unknown"`
}

func (d diff) changed() bool { return len(d.Actions) > 0 && d.Actions[0] != "no-op" }

type Document struct {
	comparisons   map[string]comparisons
	Complete      *bool
	Errored       bool
	Configuration struct {
		Root moduleConfig `json:"root_module"`
	} `json:"configuration"`
	Planned   *struct{} `json:"planned_values"`
	Resources []struct {
		Address, Type string
		Change        diff
	} `json:"resource_changes"`
	Outputs map[string]diff `json:"output_changes"`
}

func Decode(r io.Reader) (*Document, error) {
	var data Document
	dec := json.NewDecoder(r)
	if dec.Decode(&data) != nil || dec.Decode(new(any)) != io.EOF || data.Planned == nil {
		return nil, fmt.Errorf("invalid plan document")
	}
	return &data, nil
}

func (data *Document) Analyze() (Changes, bool, error) {
	var changes Changes
	for _, r := range data.Resources {
		var group *[]string
		switch strings.Join(r.Change.Actions, ",") {
		case "create":
			group = &changes.Create
		case "update":
			group = &changes.Update
		case "delete":
			group = &changes.Delete
		case "create,delete", "delete,create":
			group = &changes.Replace
		case "no-op", "read":
			continue
		default:
			return Changes{}, false, fmt.Errorf("unsupported plan action")
		}
		*group = append(*group, core.Address(r.Address))
	}
	for _, out := range data.Outputs {
		if out.changed() {
			return changes, true, nil
		}
	}
	return changes, changes.Counts() != (Counts{}), nil
}
