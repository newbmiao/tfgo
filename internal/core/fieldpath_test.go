package core

import (
	"strings"
	"testing"
)

func TestFieldPath(t *testing.T) {
	var cfg struct{ Path FieldPath }
	if err := DecodeSettings(strings.NewReader("path: pools.*.links.*.id"), &cfg); err != nil {
		t.Fatal(err)
	}
	item := func(id string) any { return map[string]any{"links": []any{nil, map[string]any{"id": id}}} }
	values := func(a, b string) any { return map[string]any{"pools": []any{item(a), item(b)}} }
	mask := map[string]any{"pools": []any{true, false}}
	for _, tc := range []struct {
		a, b string
		opts LookupOptions
		want string
	}{
		{"one", "two", LookupOptions{}, ""},
		{"two", "one", LookupOptions{}, ""},
		{"one", "one", LookupOptions{}, "one"},
		{"ONE", "one", LookupOptions{IgnoreCase: true}, "one"},
		{"hidden", "two", LookupOptions{AfterSensitive: mask}, "two"},
		{"hidden", "two", LookupOptions{Unknown: mask}, "two"},
		{"one", "one", LookupOptions{BeforeSensitive: true}, ""},
	} {
		if got := cfg.Path.UniqueString(values(tc.a, tc.b), tc.opts); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
