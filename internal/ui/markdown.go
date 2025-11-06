package ui

import (
	"strings"
	"sync"

	"github.com/charmbracelet/glamour"
)

type markdownRenderer struct {
	mu       sync.Mutex
	width    int
	renderer *glamour.TermRenderer
}

func newMarkdownRenderer() *markdownRenderer {
	return &markdownRenderer{}
}

func (r *markdownRenderer) SetWidth(width int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if width <= 0 || width == r.width {
		return
	}

	r.width = width
	r.renderer = buildRenderer(width)
}

func (r *markdownRenderer) Render(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.renderer == nil {
		if r.width <= 0 {
			r.width = 80
		}
		r.renderer = buildRenderer(r.width)
	}

	if r.renderer == nil {
		return text
	}

	out, err := r.renderer.Render(text)
	if err != nil {
		return text
	}

	return strings.TrimRight(out, "\n")
}

func buildRenderer(width int) *glamour.TermRenderer {
	r, err := glamour.NewTermRenderer(
		glamour.WithAutoStyle(),
		glamour.WithWordWrap(width),
	)
	if err == nil {
		return r
	}
	r, err = glamour.NewTermRenderer(glamour.WithWordWrap(width))
	if err == nil {
		return r
	}
	return nil
}
