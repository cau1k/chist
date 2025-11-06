package history

import (
	"encoding/json"
	"fmt"
	"strings"
)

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
