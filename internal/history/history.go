package history

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	DefaultHistoryFile = "history.jsonl"
	DisplayTimeFormat  = "2006-01-02 15:04"
	scannerMaxBuffer   = 8 * 1024 * 1024 // 8MiB per line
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

func DefaultHistoryPath() (string, error) {
	if override := os.Getenv("CODEX_HISTORY_FILE"); override != "" {
		return override, nil
	}

	base := os.Getenv("CODEX_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".codex")
	}

	return filepath.Join(base, DefaultHistoryFile), nil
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
