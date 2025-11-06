package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/cau1k/chist-v2/internal/history"
	"github.com/cau1k/chist-v2/internal/timing"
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
	headingStyle    = lipgloss.NewStyle().Bold(true)
	dayHeadingStyle = lipgloss.NewStyle().Bold(true).Underline(true)
	mutedBodyStyle  = lipgloss.NewStyle().Faint(true)

	baseChipStyle      = lipgloss.NewStyle().Bold(true).Padding(0, 1).MarginRight(1).Align(lipgloss.Center)
	userChipStyle      = baseChipStyle.Copy().Foreground(lipgloss.Color("#0f1419")).Background(lipgloss.Color("#9be7ff"))
	assistantChipStyle = baseChipStyle.Copy().Foreground(lipgloss.Color("#0f1419")).Background(lipgloss.Color("#b5f3a6"))
	timestampStyle     = lipgloss.NewStyle().Faint(true).MarginLeft(1)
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
	return s.session.ID + " " + s.session.Content()
}

func (s sessionItem) Content() string {
	if s.session == nil {
		return ""
	}
	return s.session.Content()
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
	markdown      *markdownRenderer
	renderCache   map[string]map[int]*entryRenderState
	entryHeights  map[string][]int
	timings       *timing.Reporter
}

type entryRenderState struct {
	markdown    string
	hasMarkdown bool
}

func NewModel(sessions []*history.Session, reporter *timing.Reporter) Model {
	stop := func() {}
	if reporter != nil {
		stop = reporter.Start("ui.newModel")
	}
	defer stop()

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
		markdown:     newMarkdownRenderer(),
		renderCache:  make(map[string]map[int]*entryRenderState),
		entryHeights: make(map[string][]int),
		timings:      reporter,
	}

	m.syncContent(true, false)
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
				m.syncContent(true, true)
				return m, nil
			}
		}
	}

	prevID := m.currentID
	prevOffset := m.viewport.YOffset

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

	offsetChanged := m.viewport.YOffset != prevOffset
	force := offsetChanged
	preserve := offsetChanged
	if item, ok := m.list.SelectedItem().(sessionItem); ok {
		if item.session.ID != prevID {
			force = true
			preserve = false
		}
	} else if prevID != "" {
		force = true
		preserve = false
	}

	if _, ok := msg.(list.FilterMatchesMsg); ok {
		force = true
		preserve = false
	}

	m.syncContent(force, preserve)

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

func (m *Model) syncContent(force bool, preserve bool) {
	stop := m.startTiming("ui.syncContent")
	defer stop()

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

	prevOffset := m.viewport.YOffset

	content, heights := m.renderEntries(item.session.ID, entries)
	if content == "" {
		if m.showAuxBlocks {
			content = "No messages to display."
		} else {
			content = "No visible messages. Press b to show tool calls and thinking."
		}
	}

	m.viewport.SetContent(content)
	if preserve {
		m.viewport.SetYOffset(prevOffset)
	} else {
		m.viewport.GotoTop()
	}
	if heights != nil {
		m.entryHeights[item.session.ID] = heights
	} else {
		delete(m.entryHeights, item.session.ID)
	}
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
	m.markdown.SetWidth(m.viewport.Width - 2)
	m.viewport.Height = m.height - 1
	m.syncContent(false, true)
}

func (m *Model) entriesFor(sessionID string) ([]history.Entry, error) {
	stop := m.startTiming("ui.entriesFor")
	defer stop()

	if entries, ok := m.entriesCache[sessionID]; ok {
		return entries, nil
	}

	if err, ok := m.loadErrors[sessionID]; ok {
		return nil, err
	}

	loadStop := m.startTiming("history.loadEntries")
	entries, err := history.LoadEntries(sessionID)
	loadStop()
	if err != nil {
		m.loadErrors[sessionID] = err
		return nil, err
	}

	m.entriesCache[sessionID] = entries
	return entries, nil
}

func (m *Model) renderEntries(sessionID string, entries []history.Entry) (string, []int) {
	stop := m.startTiming("ui.renderEntries")
	defer stop()

	indices := make([]int, 0, len(entries))
	for i := range entries {
		if entries[i].Hidden && !m.showAuxBlocks {
			continue
		}
		indices = append(indices, i)
	}

	if len(indices) == 0 {
		return "", nil
	}

	prevHeights := m.entryHeights[sessionID]
	focus := m.focusIndex(len(indices), prevHeights)

	const (
		initialMarkdownCount = 7
		markdownRadius       = 3
	)

	cache := m.ensureRenderCache(sessionID)

	var (
		b       strings.Builder
		lastDay string
		heights = make([]int, 0, len(indices))
	)

	for pos, idx := range indices {
		entry := entries[idx]

		useMarkdown := pos < initialMarkdownCount ||
			(focus >= 0 && absInt(pos-focus) <= markdownRadius)

		segment := m.renderEntrySegment(sessionID, idx, entry, useMarkdown, &lastDay, cache)
		if segment == "" {
			heights = append(heights, 0)
			continue
		}

		if pos > 0 && b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(segment)

		lines := countLines(segment)
		if pos > 0 {
			lines += 2
		}
		if lines <= 0 {
			lines = 1
		}
		heights = append(heights, lines)
	}

	return b.String(), heights
}

func (m *Model) renderEntrySegment(sessionID string, entryIndex int, entry history.Entry, useMarkdown bool, lastDay *string, cache map[int]*entryRenderState) string {
	parts := make([]string, 0, 2)

	dayKey, dayLabel := dayInfo(entry.When)
	if dayKey != "" && dayKey != *lastDay {
		parts = append(parts, dayHeadingStyle.Render(dayLabel))
		*lastDay = dayKey
	}

	formatted := m.formatEntry(sessionID, entryIndex, entry, useMarkdown, cache)
	if formatted == "" {
		return strings.Join(parts, "\n")
	}

	parts = append(parts, formatted)
	return strings.Join(parts, "\n")
}

func (m *Model) formatEntry(sessionID string, entryIndex int, entry history.Entry, useMarkdown bool, cache map[int]*entryRenderState) string {
	switch entry.Kind {
	case history.EntryUser:
		return m.renderConversationEntry(entry, userChipStyle, m.entryBody(sessionID, entryIndex, entry, useMarkdown, cache))
	case history.EntryAssistant:
		return m.renderConversationEntry(entry, assistantChipStyle, m.entryBody(sessionID, entryIndex, entry, useMarkdown, cache))
	case history.EntryReasoning:
		body := m.entryBody(sessionID, entryIndex, entry, useMarkdown, cache)
		meta := mutedBodyStyle.Render(headingStyle.Render(entry.Title))
		if !entry.When.IsZero() {
			meta = lipgloss.JoinHorizontal(lipgloss.Top, meta, timestampStyle.Copy().Render(entry.When.Local().Format("15:04")))
		}
		if body == "" {
			return meta
		}
		return meta + "\n" + mutedBodyStyle.Render(body)
	default:
		return m.renderGenericEntry(entry, m.entryBody(sessionID, entryIndex, entry, useMarkdown, cache))
	}
}

func (m *Model) renderConversationEntry(entry history.Entry, chip lipgloss.Style, body string) string {
	metaParts := []string{chip.Render(entry.Title)}
	if !entry.When.IsZero() {
		metaParts = append(metaParts, timestampStyle.Copy().Render(entry.When.Local().Format("15:04")))
	}

	meta := lipgloss.JoinHorizontal(lipgloss.Top, metaParts...)

	if strings.TrimSpace(body) == "" {
		return meta
	}
	return meta + "\n" + body
}

func (m *Model) renderGenericEntry(entry history.Entry, body string) string {
	header := entry.Title
	if header == "" {
		header = strings.ToUpper(string(entry.Kind))
	}

	meta := headingStyle.Render(header)
	if !entry.When.IsZero() {
		meta = lipgloss.JoinHorizontal(lipgloss.Top, meta, timestampStyle.Copy().Render(entry.When.Local().Format("15:04")))
	}

	if strings.TrimSpace(body) == "" {
		return meta
	}

	return meta + "\n" + body
}

func (m *Model) entryBody(sessionID string, entryIndex int, entry history.Entry, useMarkdown bool, cache map[int]*entryRenderState) string {
	if strings.TrimSpace(entry.Body) == "" {
		return ""
	}

	if !useMarkdown {
		delete(cache, entryIndex)
		return strings.TrimSpace(entry.Body)
	}

	state := cache[entryIndex]
	if state == nil {
		state = &entryRenderState{}
		cache[entryIndex] = state
	}

	if !state.hasMarkdown {
		stop := m.startTiming("ui.entryBody.markdown")
		state.markdown = strings.TrimSpace(m.markdown.Render(entry.Body))
		stop()
		state.hasMarkdown = true
	}

	return state.markdown
}

func (m *Model) ensureRenderCache(sessionID string) map[int]*entryRenderState {
	cache, ok := m.renderCache[sessionID]
	if !ok {
		cache = make(map[int]*entryRenderState)
		m.renderCache[sessionID] = cache
	}
	return cache
}

func (m *Model) focusIndex(total int, heights []int) int {
	if total == 0 {
		return -1
	}
	if len(heights) != total {
		return 0
	}

	offset := m.viewport.YOffset
	acc := 0
	for i, h := range heights {
		if h <= 0 {
			h = 1
		}
		if offset < acc+h {
			return i
		}
		acc += h
	}
	return total - 1
}

func (m *Model) startTiming(name string) func() {
	if m == nil || m.timings == nil || !m.timings.Enabled() {
		return func() {}
	}
	return m.timings.Start(name)
}

func dayInfo(t time.Time) (string, string) {
	if t.IsZero() {
		return "", ""
	}
	loc := time.Now().Location()
	tt := t.In(loc)
	return tt.Format("2006-01-02"), tt.Format("Monday, Jan 02 2006")
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
