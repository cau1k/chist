package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/atotto/clipboard"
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

	initialMarkdownCount = 7
	markdownRadius       = 3

	resizeDebounce = 40 * time.Millisecond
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
	desc := fmt.Sprintf("%s • %d messages", s.session.ID, len(s.session.Messages))
	cwd := s.session.CWD
	if cwd == "" {
		cwd = "(unknown)"
	}
	return desc + fmt.Sprintf(" • cwd: %s", cwd)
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
	list            list.Model
	viewport        viewport.Model
	width           int
	height          int
	currentID       string
	showAuxBlocks   bool
	entriesCache    map[string][]history.Entry
	loadErrors      map[string]error
	loading         map[string]bool
	markdown        *markdownRenderer
	renderCache     map[string]map[int]*entryRenderState
	entryHeights    map[string][]int
	lastFocus       map[string]int
	markdownVersion int
	pendingResize   bool
	pendingForce    bool
	timings         *timing.Reporter
	initCmd         tea.Cmd
	initialized     bool
}

type entryRenderState struct {
	markdown    string
	hasMarkdown bool
	version     int
}

func NewModel(sessions []*history.Session, reporter *timing.Reporter) *Model {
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

	m := &Model{
		list:            l,
		viewport:        vp,
		entriesCache:    make(map[string][]history.Entry),
		loadErrors:      make(map[string]error),
		loading:         make(map[string]bool),
		markdown:        newMarkdownRenderer(),
		renderCache:     make(map[string]map[int]*entryRenderState),
		entryHeights:    make(map[string][]int),
		lastFocus:       make(map[string]int),
		markdownVersion: 1,
		timings:         reporter,
	}

	if len(sessions) > 0 {
		session := sessions[0]
		if entries, err := history.LoadEntries(session.ID); err == nil {
			m.entriesCache[session.ID] = entries
		} else {
			m.loadErrors[session.ID] = err
		}
	}

	m.width = 80
	m.height = 24
	m.applyInitialSizing()

	m.initCmd = m.syncContent(true, false)
	return m
}

func (m *Model) Init() tea.Cmd {
	cmd := m.initCmd
	m.initCmd = nil
	return cmd
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if loaded, ok := msg.(entriesLoadedMsg); ok {
		m.handleEntriesLoaded(loaded)
		cmd := m.syncContent(true, false)
		return m, cmd
	}

	if win, ok := msg.(tea.WindowSizeMsg); ok {
		m.width = win.Width
		m.height = win.Height

		force := m.applySizing()
		cmd := m.scheduleResize(force)
		return m, cmd
	}

	if _, ok := msg.(resizeSyncMsg); ok {
		m.pendingResize = false
		force := m.pendingForce
		m.pendingForce = false
		cmd := m.syncContent(force, true)
		return m, cmd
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
				cmd := m.syncContent(true, true)
				return m, cmd
			}
		case "c":
			if m.list.FilterState() != list.Filtering {
				if item, ok := m.list.SelectedItem().(sessionItem); ok && item.session != nil {
					if cmd := copySessionIDCmd(item.session.ID); cmd != nil {
						return m, cmd
					}
				}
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
	force := false
	preserve := false

	var selected sessionItem
	itemSelected := false
	if item, ok := m.list.SelectedItem().(sessionItem); ok {
		selected = item
		itemSelected = true
	}

	if offsetChanged && itemSelected && selected.session != nil && selected.session.ID == m.currentID {
		if m.shouldRerenderOnScroll(selected.session.ID) {
			force = true
			preserve = true
		}
	}

	if itemSelected {
		if selected.session.ID != prevID {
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

	if cmd := m.syncContent(force, preserve); cmd != nil {
		cmds = append(cmds, cmd)
	}

	return m, tea.Batch(cmds...)
}

type resizeSyncMsg struct{}

func (m *Model) View() string {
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
	help := lipgloss.NewStyle().Faint(true).Render(fmt.Sprintf("↑/↓ navigate • / search • esc clear search • b toggle blocks (%s) • c copy session id • q quit", auxState))

	return lipgloss.JoinVertical(
		lipgloss.Left,
		main,
		help,
	)
}

func (m *Model) syncContent(force bool, preserve bool) tea.Cmd {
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
		return nil
	}

	if !force && item.session.ID == m.currentID {
		return nil
	}

	m.currentID = item.session.ID

	entries, cmd, err := m.ensureEntries(item.session.ID)
	if err != nil {
		fallback := strings.TrimSpace(item.Content())
		if fallback == "" {
			m.viewport.SetContent(fmt.Sprintf("Unable to load session log: %v", err))
		} else {
			m.viewport.SetContent(fmt.Sprintf("Unable to load session log: %v\n\n%s", err, fallback))
		}
		m.viewport.GotoTop()
		return nil
	}

	if entries == nil {
		fallback := strings.TrimSpace(item.Content())
		if fallback == "" {
			fallback = "(loading session)"
		}
		m.viewport.SetContent(fallback)
		m.viewport.GotoTop()
		return cmd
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
		delete(m.lastFocus, item.session.ID)
	}
	m.initialized = true
	return cmd
}

func (m *Model) applySizing() bool {
	if m.width <= 0 || m.height <= 0 {
		return false
	}

	prevViewportWidth := m.viewport.Width
	prevMarkdownWidth := m.markdown.width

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

	listHeight := m.height - helpHeight
	if listHeight < 0 {
		listHeight = 0
	}
	m.list.SetSize(listWidth, listHeight)

	newViewportWidth := m.width - listWidth - 1
	if newViewportWidth < 20 {
		newViewportWidth = 20
	}
	m.viewport.Width = newViewportWidth

	m.viewport.Height = m.height - 1
	if m.viewport.Height < 1 {
		m.viewport.Height = 1
	}

	newMarkdownWidth := newViewportWidth - 2
	if newMarkdownWidth <= 0 {
		newMarkdownWidth = newViewportWidth
	}

	markdownWidthChanged := newMarkdownWidth != prevMarkdownWidth
	if markdownWidthChanged {
		m.bumpMarkdownVersion()
	}
	m.markdown.SetWidth(newMarkdownWidth)

	return newViewportWidth != prevViewportWidth || markdownWidthChanged
}

func (m *Model) shouldRerenderOnScroll(sessionID string) bool {
	heights, ok := m.entryHeights[sessionID]
	if !ok || len(heights) == 0 {
		return true
	}

	focus := m.focusIndex(len(heights), heights)
	if focus < 0 {
		return false
	}

	prevFocus, ok := m.lastFocus[sessionID]
	if !ok {
		return true
	}

	return absInt(focus-prevFocus) >= markdownRadius
}

func (m *Model) scheduleResize(force bool) tea.Cmd {
	if !m.initialized {
		return m.syncContent(true, true)
	}

	if !force {
		return nil
	}

	if force {
		m.pendingForce = true
	}
	if m.pendingResize {
		return nil
	}

	m.pendingResize = true
	return tea.Tick(resizeDebounce, func(time.Time) tea.Msg {
		return resizeSyncMsg{}
	})
}

func (m *Model) bumpMarkdownVersion() {
	m.markdownVersion++
	if m.markdownVersion <= 0 {
		m.markdownVersion = 1
	}
}

func (m *Model) applyInitialSizing() {
	if m.width <= 0 {
		m.width = 80
	}
	if m.height <= 0 {
		m.height = 24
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
	if m.markdown.width <= 0 {
		m.markdown.SetWidth(m.viewport.Width)
	}
	m.bumpMarkdownVersion()
	m.viewport.Height = m.height - 1
	if m.viewport.Height < 1 {
		m.viewport.Height = 1
	}
}

func (m *Model) ensureEntries(sessionID string) ([]history.Entry, tea.Cmd, error) {
	stop := m.startTiming("ui.entriesFor")
	defer stop()

	if entries, ok := m.entriesCache[sessionID]; ok {
		return entries, nil, nil
	}

	if err, ok := m.loadErrors[sessionID]; ok {
		return nil, nil, err
	}

	if m.loading[sessionID] {
		return nil, nil, nil
	}

	m.loading[sessionID] = true
	return nil, m.loadEntriesCmd(sessionID), nil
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
		delete(m.lastFocus, sessionID)
		return "", nil
	}

	prevHeights := m.entryHeights[sessionID]
	focus := m.focusIndex(len(indices), prevHeights)
	m.lastFocus[sessionID] = focus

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

	if !state.hasMarkdown || state.version != m.markdownVersion {
		stop := m.startTiming("ui.entryBody.markdown")
		state.markdown = strings.TrimSpace(m.markdown.Render(entry.Body))
		stop()
		state.hasMarkdown = true
		state.version = m.markdownVersion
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

func (m *Model) loadEntriesCmd(sessionID string) tea.Cmd {
	reporter := m.timings
	return func() tea.Msg {
		stop := func() {}
		if reporter != nil {
			stop = reporter.Start("history.loadEntries")
		}
		entries, err := history.LoadEntries(sessionID)
		stop()
		return entriesLoadedMsg{sessionID: sessionID, entries: entries, err: err}
	}
}

type entriesLoadedMsg struct {
	sessionID string
	entries   []history.Entry
	err       error
}

func (m *Model) handleEntriesLoaded(msg entriesLoadedMsg) {
	delete(m.loading, msg.sessionID)
	if msg.err != nil {
		m.loadErrors[msg.sessionID] = msg.err
		return
	}
	delete(m.loadErrors, msg.sessionID)
	delete(m.renderCache, msg.sessionID)
	delete(m.entryHeights, msg.sessionID)
	delete(m.lastFocus, msg.sessionID)
	m.entriesCache[msg.sessionID] = msg.entries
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

func copySessionIDCmd(id string) tea.Cmd {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	return func() tea.Msg {
		_ = clipboard.WriteAll(id)
		return nil
	}
}
