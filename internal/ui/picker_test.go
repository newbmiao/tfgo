package ui

import (
	"errors"
	"github.com/newbmiao/tfgo/internal/core"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func TestFastSelection(t *testing.T) {
	m := newPicker(core.UIConfig{Theme: "auto", Accent: "green"}, "infra", []string{"demo001:test", "demo199:prod"})
	m.Init()
	for _, r := range "d199p" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.choice != "demo199:prod" {
		t.Fatalf("wrong environment: %q", m.choice)
	}
}

func TestNoMatchAndRecovery(t *testing.T) {
	m := newPicker(core.UIConfig{Theme: "auto", Accent: "green"}, "target", []string{"module.alpha", "module.beta"})
	m.Init()
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.PasteMsg{Content: "missing"})
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.choice != "" || len(m.visible) != 0 {
		t.Fatal("accepted a stale target")
	}
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.choice != "module.alpha" {
		t.Fatalf("did not reset cursor: %q", m.choice)
	}
}

func TestResizeAndNavigation(t *testing.T) {
	m := newPicker(core.UIConfig{Theme: "auto", Accent: "green"}, "workspace", []string{"alpha", "beta", "gamma", "delta", "long-stack-name:prod"})
	m.Init()
	m.Update(tea.WindowSizeMsg{Width: 16, Height: 7})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	for _, line := range strings.Split(m.View().Content, "\n") {
		if lipgloss.Width(line) > 16 {
			t.Fatalf("overflow: %q", line)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.choice != "long-stack-name:prod" {
		t.Fatal(m.choice)
	}
}

func TestCancellation(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEsc}, {Code: 'c', Mod: tea.ModCtrl}} {
		m := newPicker(core.UIConfig{Theme: "auto", Accent: "green"}, "apply", []string{"-refresh=false"})
		m.Init()
		if _, cmd := m.Update(key); cmd == nil || m.choice != "" {
			t.Fatal("cancel did not exit safely")
		}
	}
}

func TestTerminalTheme(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	app, err := core.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	menu := newPicker(app.UI, "workspace", []string{"demo"})
	menu.Init()
	if !strings.Contains(menu.View().Content, "38;2;123;66;188") {
		t.Fatal("default selection should be purple")
	}
	for _, tc := range []struct {
		theme, accent, noColor string
		plain                  bool
	}{
		{"auto", "green", "", false}, {"plain", "green", "", true}, {"auto", "none", "", true}, {"auto", "green", "1", true},
	} {
		t.Setenv("NO_COLOR", tc.noColor)
		m := newPicker(core.UIConfig{Theme: tc.theme, Accent: tc.accent}, "workspace", []string{"demo", "other"})
		m.Init()
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		view := m.View().Content
		if strings.Contains(view, "\x1b") == tc.plain || !strings.Contains(view, "› other") {
			t.Fatalf("selection: %q", view)
		}
		if !tc.plain && (!strings.Contains(view, "32m") || strings.Contains(view, "38;") || strings.Contains(view, "48;")) {
			t.Fatalf("expected terminal green without fixed foreground/background: %q", view)
		}
	}
}

func TestInputErrorPlainTerminal(t *testing.T) {
	m := newPicker(core.UIConfig{Theme: "plain"}, "apply flags", nil)
	m.parse = func(string) ([]string, error) {
		return nil, errors.New("Flags must start with '-'. Try -parallelism=4.")
	}
	m.Init()
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 12})
	m.Update(tea.PasteMsg{Content: "test"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	view := m.View().Content
	if !strings.Contains(view, "\nERROR  Flags") || !strings.Contains(view, "-parallelism=4") || strings.Contains(view, "\x1b") || m.search.Value() != "test" {
		t.Fatal(view)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if strings.Contains(m.View().Content, "ERROR") {
		t.Fatal("stale error after edit")
	}
}
func TestPickerClearsOnExit(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEnter}, {Code: tea.KeyTab}, {Code: tea.KeyEsc}, {Code: 'c', Mod: tea.ModCtrl}, {Code: 'd', Mod: tea.ModCtrl}} {
		m := newPicker(core.UIConfig{}, "workspace", []string{"demo", "other"})
		m.blocks = true
		if m.View().Content == "" {
			t.Fatal("missing choices")
		}
		if _, cmd := m.Update(key); cmd == nil || m.View().Content != "" {
			t.Errorf("%s left the menu visible", key.String())
		}
	}
	m := newPicker(core.UIConfig{}, "flags", nil)
	m.parse = func(s string) ([]string, error) { return []string{s}, nil }
	m.Init()
	m.Update(tea.PasteMsg{Content: "-parallelism=2"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.View().Content != "" || len(m.args) != 1 || m.args[0] != "-parallelism=2" {
		t.Fatal("input was left visible or lost")
	}
}
