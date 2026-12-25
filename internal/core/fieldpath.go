package core

import (
	"fmt"
	"strconv"
	"strings"
)

// FieldPath is a dotted attribute path. A star visits every list element.
type FieldPath []any

func (p *FieldPath) UnmarshalText(text []byte) error {
	var path FieldPath
	for _, part := range strings.Split(string(text), ".") {
		if strings.TrimSpace(part) == "" {
			return fmt.Errorf("empty field path component in %q", text)
		}
		if n, err := strconv.Atoi(part); err == nil {
			if n < 0 {
				return fmt.Errorf("negative index in %q", text)
			}
			path = append(path, n)
		} else {
			path = append(path, part)
		}
	}
	*p = path
	return nil
}

func Child(v, key any) any {
	switch m := v.(type) {
	case map[string]any:
		if k, ok := key.(string); ok {
			return m[k]
		}
	case []any:
		if i, ok := key.(int); ok && i >= 0 && i < len(m) {
			return m[i]
		}
	}
	return nil
}

type LookupOptions struct {
	IgnoreCase                               bool
	BeforeSensitive, AfterSensitive, Unknown any
}

// UniqueString returns an empty string for absent or conflicting public values.
// Masks follow the same path as the value, including list positions.
func (p FieldPath) UniqueString(value any, options LookupOptions) string {
	var result string
	var visit func(FieldPath, any, [3]any) bool
	visit = func(path FieldPath, v any, m [3]any) bool {
		if v == nil || m[0] == true || m[1] == true || m[2] == true {
			return true
		}
		if len(path) == 0 {
			s, _ := v.(string)
			if s == "" {
				return true
			}
			if options.IgnoreCase {
				s = strings.ToLower(s)
			}
			if result != "" && result != s {
				return false
			}
			result = s
			return true
		}
		descend := func(key any) bool {
			return visit(path[1:], Child(v, key), [3]any{Child(m[0], key), Child(m[1], key), Child(m[2], key)})
		}
		if path[0] != "*" {
			return descend(path[0])
		}
		items, _ := v.([]any)
		for i := range items {
			if !descend(i) {
				return false
			}
		}
		return true
	}
	if !visit(p, value, [3]any{options.BeforeSensitive, options.AfterSensitive, options.Unknown}) {
		return ""
	}
	return result
}
