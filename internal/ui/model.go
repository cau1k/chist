package ui

import (
	"fmt"

	"github.com/cau1k/chist-v2/internal/history"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	minListWidth = 32
	helpHeight   = 2
)

type sessionItem struct {
	session *history.Session
}

func (s sessionItem) Title() string {
	if s.session == nil {
		return ""
	}

	return fmt.Sprintf("%s — %s", s.session.Last.Format(history.DisplayTimeFormat), s.session.Snippet)
}

func (s sessionItem) Description() string {
	if s.session == nil {
		return ""
	}
	return fmt.Sprintf("%s • %d messages", s.session.ID, len(s.session.Messages))
}

func (s sessionItem) FilterValue() string {
	if s.session == nil {
		return ""
	}
	return s.session.ID + " " + s.session.Content
}

func (s sessionItem) Content() string {
	if s.session == nil {
		return ""
	}
	return s.session.Content
}

type Model struct {
	list      list.Model
	viewport  viewport.Model
	width     int
	height    int
	currentID string
}

func NewModel(sessions []*history.Session) Model {
	items := make([]list.Item, len(sessions))
	for i := range sessions {
		items[i] = sessionItem{session: sessions[i]}
	}

	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = true

	l := list.New(items, delegate, 0, 0)
	l.Title = "Codex Sessions"
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetShowHelp(false)

	vp := viewport.New(0, 0)

	m := Model{
		list:     l,
		viewport: vp,
	}

	m.syncContent(true)
	return m
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if win, ok := msg.(tea.WindowSizeMsg); ok {
		m.width = win.Width
		m.height = win.Height
		m.applySizing()
		return m, nil
	}

	if key, ok := msg.(tea.KeyMsg); ok {
		if key.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}

	prevID := m.currentID

	var cmds []tea.Cmd

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	if cmd != nil {
		cmds = append(cmds, cmd)
	}

	m.viewport, cmd = m.viewport.Update(msg)
	if cmd != nil {
		cmds = append(cmds, cmd)
	}

	force := false
	if item, ok := m.list.SelectedItem().(sessionItem); ok {
		if item.session.ID != prevID {
			force = true
		}
	} else if prevID != "" {
		force = true
	}

	if _, ok := msg.(list.FilterMatchesMsg); ok {
		force = true
	}

	m.syncContent(force)

	return m, tea.Batch(cmds...)
}

func (m Model) View() string {
	if m.width == 0 || m.height == 0 {
		return "Loading..."
	}

	main := lipgloss.JoinHorizontal(
		lipgloss.Top,
		m.list.View(),
		lipgloss.NewStyle().Width(1).Render(""),
		m.viewport.View(),
	)

	help := lipgloss.NewStyle().Faint(true).Render("↑/↓ navigate • / search • esc clear search • q quit")

	return lipgloss.JoinVertical(
		lipgloss.Left,
		main,
		help,
	)
}

func (m *Model) syncContent(force bool) {
	item, ok := m.list.SelectedItem().(sessionItem)
	if !ok {
		if len(m.list.VisibleItems()) == 0 {
			m.viewport.SetContent("No sessions match the current filter.")
		} else {
			m.viewport.SetContent("No session selected.")
		}
		m.currentID = ""
		return
	}

	if !force && item.session.ID == m.currentID {
		return
	}

	m.currentID = item.session.ID
	m.viewport.SetContent(item.Content())
	m.viewport.GotoTop()
}

func (m *Model) applySizing() {
	if m.width <= 0 || m.height <= 0 {
		return
	}

	listWidth := m.width / 3
	if listWidth < minListWidth {
		listWidth = minListWidth
	}
	if listWidth > m.width-20 {
		listWidth = m.width - 20
	}
	if listWidth < minListWidth {
		listWidth = minListWidth
	}

	m.list.SetSize(listWidth, m.height-helpHeight)
	m.viewport.Width = m.width - listWidth - 1
	if m.viewport.Width < 20 {
		m.viewport.Width = 20
	}
	m.viewport.Height = m.height - 1
	m.syncContent(false)
}
