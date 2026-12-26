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
	t.Setenv("NO_COLOR", "1")
	m := newPicker(core.UIConfig{Theme: "auto", Accent: "green"}, "target", []string{"module.alpha", "module.beta"})
	m.Init()
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if view := m.View().Content; strings.Contains(view, "\x1b") || !strings.Contains(view, "› module.beta") {
		t.Fatalf("selection without color: %q", view)
	}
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
	for line := range strings.SplitSeq(m.View().Content, "\n") {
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
			t.Fatal("missing choices before exit")
		}
		if _, cmd := m.Update(key); cmd == nil || m.View().Content != "" {
			t.Errorf("%s left the menu visible", key.String())
		}
		if (key.Code == tea.KeyEsc || key.Mod == tea.ModCtrl) && m.choice != "" {
			t.Errorf("cancel selected %q", m.choice)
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
