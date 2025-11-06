package history

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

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
	When   time.Time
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

		ts := parseTimestamp(envelope.Timestamp)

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
						When:   ts,
					})
				}
			case "agent_message":
				message := strings.TrimSpace(payload.Message)
				if message != "" {
					entries = append(entries, Entry{
						Kind:  EntryAssistant,
						Title: "Assistant",
						Body:  message,
						When:  ts,
					})
				}
			case "user_message":
				message := strings.TrimSpace(payload.Message)
				if message != "" {
					entries = append(entries, Entry{
						Kind:  EntryUser,
						Title: "User",
						Body:  message,
						When:  ts,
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
						When:   ts,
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
						When:   ts,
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
						When:   ts,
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

type logEnvelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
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

func parseTimestamp(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}

	// common Codex timestamps follow RFC3339Nano
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts
	}
	return time.Time{}
}
