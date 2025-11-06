package ui

import (
	"fmt"
	"strings"

	"github.com/cau1k/chist-v2/internal/history"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	minListWidth = 32
	helpHeight   = 2
)

var (
	headingStyle   = lipgloss.NewStyle().Bold(true)
	mutedBodyStyle = lipgloss.NewStyle().Faint(true)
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
	list          list.Model
	viewport      viewport.Model
	width         int
	height        int
	currentID     string
	showAuxBlocks bool
	entriesCache  map[string][]history.Entry
	loadErrors    map[string]error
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

	keyMap := list.DefaultKeyMap()
	keyMap.PrevPage = key.NewBinding(
		key.WithKeys("left", "h", "pgup", "u"),
		key.WithHelp("←/h/pgup", "prev page"),
	)
	l.KeyMap = keyMap

	vp := viewport.New(0, 0)

	m := Model{
		list:         l,
		viewport:     vp,
		entriesCache: make(map[string][]history.Entry),
		loadErrors:   make(map[string]error),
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
		switch key.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "q":
			if m.list.FilterState() != list.Filtering {
				return m, tea.Quit
			}
		case "b":
			if m.list.FilterState() != list.Filtering {
				m.showAuxBlocks = !m.showAuxBlocks
				m.syncContent(true)
				return m, nil
			}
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

	auxState := "hidden"
	if m.showAuxBlocks {
		auxState = "visible"
	}
	help := lipgloss.NewStyle().Faint(true).Render(fmt.Sprintf("↑/↓ navigate • / search • esc clear search • b toggle blocks (%s) • q quit", auxState))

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

	entries, err := m.entriesFor(item.session.ID)
	if err != nil {
		fallback := strings.TrimSpace(item.Content())
		if fallback == "" {
			m.viewport.SetContent(fmt.Sprintf("Unable to load session log: %v", err))
		} else {
			m.viewport.SetContent(fmt.Sprintf("Unable to load session log: %v\n\n%s", err, fallback))
		}
		m.viewport.GotoTop()
		return
	}

	content := renderEntries(entries, m.showAuxBlocks)
	if content == "" {
		if m.showAuxBlocks {
			content = "No messages to display."
		} else {
			content = "No visible messages. Press b to show tool calls and thinking."
		}
	}

	m.viewport.SetContent(content)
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

func (m *Model) entriesFor(sessionID string) ([]history.Entry, error) {
	if entries, ok := m.entriesCache[sessionID]; ok {
		return entries, nil
	}

	if err, ok := m.loadErrors[sessionID]; ok {
		return nil, err
	}

	entries, err := history.LoadEntries(sessionID)
	if err != nil {
		m.loadErrors[sessionID] = err
		return nil, err
	}

	m.entriesCache[sessionID] = entries
	return entries, nil
}

func renderEntries(entries []history.Entry, showAux bool) string {
	segments := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Hidden && !showAux {
			continue
		}
		segments = append(segments, formatEntry(entry))
	}
	return strings.Join(segments, "\n\n")
}

func formatEntry(entry history.Entry) string {
	header := entry.Title
	if header == "" {
		header = strings.ToUpper(string(entry.Kind))
	}

	body := indentBody(entry.Body)
	if body == "" {
		return headingStyle.Render(header)
	}

	if entry.Kind == history.EntryReasoning {
		body = mutedBodyStyle.Render(body)
	}

	return headingStyle.Render(header) + "\n" + body
}

func indentBody(body string) string {
	if body == "" {
		return ""
	}
	return "  " + strings.ReplaceAll(body, "\n", "\n  ")
}
