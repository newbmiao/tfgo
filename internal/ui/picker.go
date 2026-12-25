// Package ui keeps interactive prompts off stdout so commands can emit JSON.
package ui

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/newbmiao/tfgo/internal/core"
)

var ErrCancelled = errors.New("selection cancelled")

func interactive() bool {
	return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stderr.Fd())
}

type Decision int

const (
	Cancel Decision = iota
	Approve
	Skip
)

func Confirm(question string, batch bool) Decision {
	if !interactive() {
		return Cancel
	}
	hint := " [y/N] "
	if batch {
		hint = " [y apply / s skip / N cancel batch] "
	}
	fmt.Fprint(os.Stderr, question+hint)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err == nil {
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return Approve
		case "s", "skip":
			if batch {
				return Skip
			}
		}
	}
	return Cancel
}

func Pick(cfg core.UIConfig, title string, items []string) (string, error) {
	return newPicker(cfg, title, items).run()
}

// PickTarget loads live instances only on Tab or when no local blocks exist.
func PickTarget(cfg core.UIConfig, op string, blocks []string, load func(string) ([]string, error)) (string, error) {
	query, block := "", ""
	if len(blocks) > 0 {
		m := newPicker(cfg, op+" · Select target", blocks)
		m.blocks = true
		target, err := m.run()
		if err != nil || !m.instances {
			return target, err
		}
		query = m.search.Value()
		block = target
	}
	items, err := load(block)
	if err != nil {
		return "", err
	}
	m := newPicker(cfg, op+" · Select instance", items)
	m.search.SetValue(query)
	m.refilter()
	return m.run()
}

func Input(cfg core.UIConfig, title, hint string, parse func(string) ([]string, error)) ([]string, error) {
	m := newPicker(cfg, title, nil)
	m.parse = parse
	m.search.Prompt = "> "
	m.search.Placeholder = hint
	_, err := m.run()
	return m.args, err
}

func (m *picker) run() (string, error) {
	if m.parse == nil && len(m.items) == 0 {
		return "", errors.New("no choices available")
	}
	if !interactive() {
		return "", errors.New("menu requires a terminal; specify the workspace and command explicitly")
	}
	_, err := tea.NewProgram(m, tea.WithInput(os.Stdin), tea.WithOutput(os.Stderr)).Run()
	if err != nil {
		return "", err
	}
	if m.choice == "" && !m.instances {
		return "", ErrCancelled
	}
	return m.choice, nil
}

type picker struct {
	blocks, instances, done bool
	parse                   func(string) ([]string, error)
	args                    []string
	invalid                 error
	highlight               lipgloss.Style
	plain                   bool
	title, choice           string
	items, visible          []string
	search                  textinput.Model
	cursor, width, height   int
}

func newPicker(cfg core.UIConfig, title string, items []string) *picker {
	m := &picker{title: title, items: items, visible: items, search: textinput.New(), width: 72, height: 10}
	accent := cfg.Accent
	m.plain = cfg.Theme == "plain" || accent == "none" || os.Getenv("NO_COLOR") != ""
	// Inherit editor foreground and background, including during theme changes.
	styles := m.search.Styles()
	styles.Focused = textinput.StyleState{Placeholder: lipgloss.NewStyle().Faint(true)}
	styles.Cursor.Color = nil
	if !m.plain {
		if code, ok := map[string]string{"green": "2", "yellow": "3", "magenta": "5", "cyan": "6"}[accent]; ok {
			accent = code
		}
		m.highlight = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(accent))
		styles.Focused.Prompt = m.highlight
	}
	styles.Blurred = styles.Focused
	m.search.SetStyles(styles)
	m.search.Prompt = "/ "
	m.search.Placeholder = "Type to filter"
	return m
}

func (m *picker) Init() tea.Cmd { return m.search.Focus() }

func (m *picker) quit() (tea.Model, tea.Cmd) {
	m.done = true
	return m, tea.Quit
}

func (m *picker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(1, k.Width)
		m.height = max(1, min(12, k.Height-4))
		m.search.SetWidth(max(1, m.width-3))
		return m, nil
	case tea.KeyPressMsg:
		switch k.String() {
		case "tab":
			if m.blocks && len(m.visible) > 0 {
				m.choice = m.visible[m.cursor]
				m.instances = true
				return m.quit()
			}
			return m, nil
		case "esc", "ctrl+c", "ctrl+d":
			return m.quit()
		case "enter":
			if m.parse != nil {
				line := strings.TrimSpace(m.search.Value())
				m.args, m.invalid = m.parse(line)
				if m.invalid != nil {
					return m, nil
				}
				m.choice = line
				return m.quit()
			}
			if len(m.visible) > 0 {
				m.choice = m.visible[m.cursor]
				return m.quit()
			}
			return m, nil
		case "up", "ctrl+p":
			m.cursor--
		case "down", "ctrl+n":
			m.cursor++
		case "pgup":
			m.cursor -= m.height
		case "pgdown":
			m.cursor += m.height
		default:
			return m.filter(msg)
		}
		m.cursor = max(0, min(m.cursor, len(m.visible)-1))
		return m, nil
	}
	return m.filter(msg)
}

func (m *picker) filter(msg tea.Msg) (tea.Model, tea.Cmd) {
	old := m.search.Value()
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	if m.search.Value() != old {
		m.invalid = nil
		if m.parse == nil {
			m.refilter()
		}
	}
	return m, cmd
}

func (m *picker) refilter() {
	q := m.search.Value()
	m.cursor = 0
	m.visible = m.items
	if q != "" {
		// Resolve synchronously so a fast Enter can never accept the previous query.
		ranks := list.DefaultFilter(q, m.items)
		m.visible = make([]string, len(ranks))
		for i, r := range ranks {
			m.visible[i] = m.items[r.Index]
		}
	}
}

func (m *picker) View() tea.View {
	if m.done {
		return tea.NewView("")
	}
	clip := func(s string) string { return ansi.Truncate(s, m.width, "…") }
	title := m.title
	if len(m.visible) != len(m.items) {
		title += fmt.Sprintf("  %d/%d", len(m.visible), len(m.items))
	}
	lines := []string{lipgloss.NewStyle().Bold(true).Render(clip(title)), clip(m.search.View())}
	start := max(0, min(m.cursor-m.height/2, len(m.visible)-m.height))
	for i := start; i < min(start+m.height, len(m.visible)); i++ {
		row := clip("  " + m.visible[i])
		if i == m.cursor {
			row = m.highlight.Render(clip("› " + m.visible[i]))
		}
		lines = append(lines, row)
	}
	if m.parse == nil && len(m.visible) == 0 {
		lines = append(lines, clip("No matches"))
	}
	help := "↑↓ Move   Enter Select   Esc Cancel"
	if m.parse != nil {
		if m.invalid != nil {
			warning := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1")).Width(m.width)
			lines = append(lines, warning.Render("ERROR  "+m.invalid.Error()))
		}
		help = "Enter Submit   Esc Cancel"
	} else if m.blocks {
		help = "Enter All instances   Tab Choose one   Esc Cancel"
	}
	lines = append(lines, lipgloss.NewStyle().Faint(true).Render(clip(help)))
	content := strings.Join(lines, "\n")
	if m.plain {
		content = ansi.Strip(content)
	}
	return tea.NewView(content)
}
