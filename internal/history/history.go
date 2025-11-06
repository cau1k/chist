package history

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultHistoryFile = "history.jsonl"
	DisplayTimeFormat  = "2006-01-02 15:04"
	scannerMaxBuffer   = 8 * 1024 * 1024 // 8MiB per line
	sessionsDirName    = "sessions"
)

var (
	sessionIndexOnce sync.Once
	sessionIndex     map[string]string
	sessionIndexErr  error
)

type rawRecord struct {
	SessionID string `json:"session_id"`
	Timestamp int64  `json:"ts"`
	Text      string `json:"text"`
}

type Message struct {
	When time.Time
	Text string
}

type Session struct {
	ID       string
	First    time.Time
	Last     time.Time
	Messages []Message
	Snippet  string
	Content  string
}

type EntryKind string

const (
	EntryUser       EntryKind = "user"
	EntryAssistant  EntryKind = "assistant"
	EntryToolCall   EntryKind = "tool-call"
	EntryToolResult EntryKind = "tool-result"
	EntryReasoning  EntryKind = "reasoning"
	EntrySystem     EntryKind = "system"
)

type Entry struct {
	Kind   EntryKind
	Title  string
	Body   string
	Hidden bool
}

var ErrSessionLogNotFound = errors.New("session log not found")

func DefaultHistoryPath() (string, error) {
	if override := os.Getenv("CODEX_HISTORY_FILE"); override != "" {
		return override, nil
	}

	base, err := codexDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(base, DefaultHistoryFile), nil
}

func codexDir() (string, error) {
	if override := os.Getenv("CODEX_HOME"); override != "" {
		return override, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".codex"), nil
}

func Load(path string) ([]*Session, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), scannerMaxBuffer)

	sessions := make(map[string]*Session)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var record rawRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			return nil, fmt.Errorf("decode history: %w", err)
		}

		when := time.Unix(record.Timestamp, 0)
		msg := Message{When: when, Text: record.Text}

		sessionRec, ok := sessions[record.SessionID]
		if !ok {
			sessionRec = &Session{
				ID:    record.SessionID,
				First: when,
				Last:  when,
			}
			sessions[record.SessionID] = sessionRec
		}

		sessionRec.Messages = append(sessionRec.Messages, msg)
		if when.Before(sessionRec.First) {
			sessionRec.First = when
		}
		if when.After(sessionRec.Last) {
			sessionRec.Last = when
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	out := make([]*Session, 0, len(sessions))
	for _, s := range sessions {
		s.deriveContent()
		out = append(out, s)
	}

	if len(out) == 0 {
		return nil, errors.New("no sessions found")
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Last.After(out[j].Last)
	})

	return out, nil
}

func (s *Session) deriveContent() {
	if len(s.Messages) == 0 {
		s.Snippet = "(empty session)"
		s.Content = ""
		return
	}

	var b strings.Builder
	for i, msg := range s.Messages {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(fmt.Sprintf("[%s]\n", msg.When.Format(DisplayTimeFormat)))
		b.WriteString(msg.Text)
		b.WriteString("\n")
	}
	s.Content = strings.TrimSpace(b.String())

	firstText := strings.TrimSpace(s.Messages[0].Text)
	firstText = strings.ReplaceAll(firstText, "\n", " ")
	if len(firstText) > 80 {
		firstText = firstText[:77] + "..."
	}
	s.Snippet = firstText
}

func LoadEntries(sessionID string) ([]Entry, error) {
	index, err := sessionLogIndex()
	if err != nil {
		return nil, err
	}

	path, ok := index[sessionID]
	if !ok {
		return nil, ErrSessionLogNotFound
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), scannerMaxBuffer)

	var (
		entries   []Entry
		toolNames = make(map[string]string)
	)

	for scanner.Scan() {
		line := scanner.Bytes()

		var envelope logEnvelope
		if err := json.Unmarshal(line, &envelope); err != nil {
			continue
		}

		switch envelope.Type {
		case "event_msg":
			var payload eventPayload
			if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
				continue
			}

			switch payload.Type {
			case "agent_reasoning":
				text := strings.TrimSpace(payload.Text)
				if text != "" {
					entries = append(entries, Entry{
						Kind:   EntryReasoning,
						Title:  "Thinking",
						Body:   text,
						Hidden: true,
					})
				}
			case "agent_message":
				message := strings.TrimSpace(payload.Message)
				if message != "" {
					entries = append(entries, Entry{
						Kind:  EntryAssistant,
						Title: "Assistant",
						Body:  message,
					})
				}
			case "user_message":
				message := strings.TrimSpace(payload.Message)
				if message != "" {
					entries = append(entries, Entry{
						Kind:  EntryUser,
						Title: "User",
						Body:  message,
					})
				}
			}

		case "response_item":
			var payload responsePayload
			if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
				continue
			}

			switch payload.Type {
			case "function_call":
				body := renderToolCall(payload.Name, payload.Arguments)
				if body != "" {
					entries = append(entries, Entry{
						Kind:   EntryToolCall,
						Title:  fmt.Sprintf("Tool call: %s", payload.Name),
						Body:   body,
						Hidden: true,
					})
				}
				if payload.CallID != "" && payload.Name != "" {
					toolNames[payload.CallID] = payload.Name
				}
			case "function_call_output":
				body := renderToolOutput(payload.Output)
				if body != "" {
					title := "Tool result"
					if name, ok := toolNames[payload.CallID]; ok && name != "" {
						title = fmt.Sprintf("Tool result: %s", name)
					}
					entries = append(entries, Entry{
						Kind:   EntryToolResult,
						Title:  title,
						Body:   body,
						Hidden: true,
					})
				}
			case "reasoning":
				text := renderReasoningSummary(payload.Summary)
				if text != "" {
					entries = append(entries, Entry{
						Kind:   EntryReasoning,
						Title:  "Thinking",
						Body:   text,
						Hidden: true,
					})
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	return entries, nil
}

func sessionLogIndex() (map[string]string, error) {
	sessionIndexOnce.Do(func() {
		base, err := codexDir()
		if err != nil {
			sessionIndexErr = err
			return
		}

		index, err := buildSessionIndex(filepath.Join(base, sessionsDirName))
		if err != nil {
			sessionIndexErr = err
			return
		}

		sessionIndex = index
	})

	if sessionIndexErr != nil {
		return nil, sessionIndexErr
	}
	return sessionIndex, nil
}

func buildSessionIndex(root string) (map[string]string, error) {
	info, err := os.Stat(root)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return map[string]string{}, nil
	}

	index := make(map[string]string)

	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if filepath.Ext(path) != ".jsonl" {
			return nil
		}

		base := filepath.Base(path)
		name := strings.TrimSuffix(base, ".jsonl")
		parts := strings.Split(name, "-")
		if len(parts) == 0 {
			return nil
		}
		id := parts[len(parts)-1]
		if id == "" {
			return nil
		}
		if _, exists := index[id]; !exists {
			index[id] = path
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return index, nil
}

type logEnvelope struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type eventPayload struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Message string `json:"message"`
	Kind    string `json:"kind"`
}

type responsePayload struct {
	Type      string            `json:"type"`
	Role      string            `json:"role"`
	Content   []structuredText  `json:"content"`
	Name      string            `json:"name"`
	Arguments string            `json:"arguments"`
	CallID    string            `json:"call_id"`
	Output    string            `json:"output"`
	Summary   []summaryFragment `json:"summary"`
}

type structuredText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type summaryFragment struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallArguments struct {
	Command                []string `json:"command"`
	Workdir                string   `json:"workdir"`
	TimeoutMS              *int     `json:"timeout_ms"`
	WithEscalated          bool     `json:"with_escalated_permissions"`
	Justification          string   `json:"justification"`
	AdditionalPromptTokens int      `json:"additional_prompt_tokens"`
}

type toolCallOutput struct {
	Output   string         `json:"output"`
	Metadata toolCallMeta   `json:"metadata"`
	Error    string         `json:"error"`
	Extra    map[string]any `json:"extra"`
}

type toolCallMeta struct {
	ExitCode        *int     `json:"exit_code"`
	DurationSeconds *float64 `json:"duration_seconds"`
}

func renderToolCall(name, rawArgs string) string {
	if rawArgs == "" {
		return ""
	}

	var args toolCallArguments
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return strings.TrimSpace(rawArgs)
	}

	var b strings.Builder
	if len(args.Command) > 0 {
		b.WriteString("command: ")
		b.WriteString(strings.Join(args.Command, " "))
		b.WriteString("\n")
	}
	if args.Workdir != "" {
		b.WriteString("workdir: ")
		b.WriteString(args.Workdir)
		b.WriteString("\n")
	}
	if args.TimeoutMS != nil {
		b.WriteString("timeout_ms: ")
		b.WriteString(fmt.Sprintf("%d", *args.TimeoutMS))
		b.WriteString("\n")
	}
	if args.WithEscalated {
		b.WriteString("with_escalated_permissions: true\n")
	}
	if args.Justification != "" {
		b.WriteString("justification: ")
		b.WriteString(args.Justification)
		b.WriteString("\n")
	}
	if args.AdditionalPromptTokens > 0 {
		b.WriteString("additional_prompt_tokens: ")
		b.WriteString(fmt.Sprintf("%d", args.AdditionalPromptTokens))
		b.WriteString("\n")
	}

	return strings.TrimSpace(b.String())
}

func renderToolOutput(raw string) string {
	if raw == "" {
		return ""
	}

	var out toolCallOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return strings.TrimSpace(raw)
	}

	var b strings.Builder
	result := strings.TrimSpace(out.Output)
	if result != "" {
		b.WriteString(result)
	}

	if out.Error != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("error: ")
		b.WriteString(out.Error)
	}

	if out.Metadata.ExitCode != nil || out.Metadata.DurationSeconds != nil {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		metaParts := make([]string, 0, 2)
		if out.Metadata.ExitCode != nil {
			metaParts = append(metaParts, fmt.Sprintf("exit_code=%d", *out.Metadata.ExitCode))
		}
		if out.Metadata.DurationSeconds != nil {
			metaParts = append(metaParts, fmt.Sprintf("duration=%.2fs", *out.Metadata.DurationSeconds))
		}
		b.WriteString("(")
		b.WriteString(strings.Join(metaParts, ", "))
		b.WriteString(")")
	}

	return strings.TrimSpace(b.String())
}

func renderReasoningSummary(parts []summaryFragment) string {
	if len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	for i, part := range parts {
		text := strings.TrimSpace(part.Text)
		if text == "" {
			continue
		}
		if i > 0 && b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(text)
	}
	return strings.TrimSpace(b.String())
}
