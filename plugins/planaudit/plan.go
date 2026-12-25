package planaudit

import (
	"fmt"
	"github.com/newbmiao/tfgo/internal/core"
	"strings"
)

const Folder = "tmp/terraform-plans/"
const Native = core.RuntimeDir + "/plans/"

type Changes struct {
	Create  []string `json:"create,omitempty"`
	Update  []string `json:"update,omitempty"`
	Delete  []string `json:"delete,omitempty"`
	Replace []string `json:"replace,omitempty"`
}

func (c *Changes) groups() [4][]string {
	return [4][]string{c.Create, c.Update, c.Delete, c.Replace}
}

func (c *Changes) Redact() {
	for _, group := range c.groups() {
		for i, addr := range group {
			group[i] = core.Address(addr)
		}
	}
}

var signs = [...]string{"+", "~", "-", "±"}

func (c *Changes) Details() []string {
	if c == nil {
		return nil
	}
	var result []string
	for i, group := range c.groups() {
		for _, addr := range group {
			result = append(result, signs[i]+addr)
		}
	}
	return result
}

type Counts struct{ Create, Update, Delete, Replace int }

func (c *Changes) Counts() Counts {
	return Counts{len(c.Create), len(c.Update), len(c.Delete), len(c.Replace)}
}

func (c Counts) Summary() string {
	var parts []string
	for i, n := range [...]int{c.Create, c.Update, c.Delete, c.Replace} {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", signs[i], n))
		}
	}
	return strings.Join(parts, " ")
}
