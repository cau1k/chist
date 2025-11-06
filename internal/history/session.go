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
	"sync"
	"time"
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
	ID          string
	First       time.Time
	Last        time.Time
	Messages    []Message
	Snippet     string
	CWD         string
	contentOnce sync.Once
	content     string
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
		if sessionRec.CWD == "" {
			if cwd := detectCWD(msg.Text); cwd != "" {
				sessionRec.CWD = cwd
			}
		}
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

	populateSessionMetadata(sessions)

	out := make([]*Session, 0, len(sessions))
	for _, s := range sessions {
		s.prepareSnippet()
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

func (s *Session) prepareSnippet() {
	if len(s.Messages) == 0 {
		s.Snippet = "(empty session)"
		return
	}

	firstText := strings.TrimSpace(s.Messages[0].Text)
	firstText = strings.ReplaceAll(firstText, "\n", " ")
	if len(firstText) > 80 {
		firstText = firstText[:77] + "..."
	}
	s.Snippet = firstText
}

func (s *Session) Content() string {
	if s == nil {
		return ""
	}

	s.contentOnce.Do(func() {
		if len(s.Messages) == 0 {
			s.content = ""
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
		s.content = strings.TrimSpace(b.String())
	})

	return s.content
}

func detectCWD(text string) string {
	lines := strings.Split(text, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "cwd:"):
			return normalizeCWD(trimmed[len("cwd:"):])
		case strings.HasPrefix(lower, "workdir:"):
			return normalizeCWD(trimmed[len("workdir:"):])
		}
	}
	return ""
}

func normalizeCWD(raw string) string {
	value := strings.TrimSpace(raw)
	value = strings.Trim(value, "\"'")
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "~") {
		return value
	}
	clean := filepath.Clean(value)
	if clean == "." {
		return clean
	}
	return abbreviateHome(clean)
}

var (
	homePathOnce sync.Once
	cachedHome   string
)

func abbreviateHome(path string) string {
	if path == "" {
		return ""
	}
	home := getHomePath()
	if home == "" {
		return path
	}
	cleanPath := filepath.Clean(path)
	if cleanPath == home {
		return "~"
	}
	sep := string(os.PathSeparator)
	if strings.HasPrefix(cleanPath, home+sep) {
		return "~" + cleanPath[len(home):]
	}
	return path
}

func getHomePath() string {
	homePathOnce.Do(func() {
		if dir, err := os.UserHomeDir(); err == nil {
			cachedHome = filepath.Clean(dir)
		}
	})
	return cachedHome
}

func populateSessionMetadata(sessions map[string]*Session) {
	if len(sessions) == 0 {
		return
	}

	index, err := sessionLogIndex()
	if err != nil {
		return
	}

	for id, sess := range sessions {
		if sess == nil || sess.CWD != "" {
			continue
		}

		path, ok := index[id]
		if !ok {
			continue
		}

		if cwd := extractCWDFromLog(path); cwd != "" {
			sess.CWD = cwd
		}
	}
}

func extractCWDFromLog(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), scannerMaxBuffer)

	for scanner.Scan() {
		var envelope struct {
			Type    string `json:"type"`
			Payload struct {
				CWD string `json:"cwd"`
			} `json:"payload"`
		}

		if err := json.Unmarshal(scanner.Bytes(), &envelope); err != nil {
			continue
		}
		if envelope.Type == "session_meta" {
			return normalizeCWD(envelope.Payload.CWD)
		}
	}

	if err := scanner.Err(); err != nil {
		return ""
	}

	return ""
}
