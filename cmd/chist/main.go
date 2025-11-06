package main

import (
	"flag"
	"log"

	"github.com/cau1k/chist-v2/internal/history"
	"github.com/cau1k/chist-v2/internal/ui"
	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	pathFlag := flag.String("file", "", "Path to history JSONL file (defaults to $CODEX_HOME/history.jsonl)")
	flag.Parse()

	historyPath := *pathFlag
	if historyPath == "" {
		var err error
		historyPath, err = history.DefaultHistoryPath()
		if err != nil {
			log.Fatalf("locate history file: %v", err)
		}
	}

	sessions, err := history.Load(historyPath)
	if err != nil {
		log.Fatalf("load history: %v", err)
	}

	model := ui.NewModel(sessions)

	if _, err := tea.NewProgram(model, tea.WithAltScreen()).Run(); err != nil {
		log.Fatalf("run program: %v", err)
	}
}
