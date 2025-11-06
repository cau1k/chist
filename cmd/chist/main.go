package main

import (
	"flag"
	"log"
	"os"

	"github.com/cau1k/chist-v2/internal/history"
	"github.com/cau1k/chist-v2/internal/timing"
	"github.com/cau1k/chist-v2/internal/ui"
	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	pathFlag := flag.String("file", "", "Path to history JSONL file (defaults to $CODEX_HOME/history.jsonl)")
	timingsFlag := flag.Bool("timings", false, "Print timing diagnostics for key rendering steps")
	flag.Parse()

	reporter := timing.NewReporter(*timingsFlag, os.Stderr)
	if reporter.Enabled() {
		defer func() {
			reporter.Flush()
		}()
	}

	historyPath := *pathFlag
	if historyPath == "" {
		var err error
		historyPath, err = history.DefaultHistoryPath()
		if err != nil {
			log.Fatalf("locate history file: %v", err)
		}
	}

	stop := reporter.Start("history.load")
	sessions, err := history.Load(historyPath)
	stop()
	if err != nil {
		log.Fatalf("load history: %v", err)
	}

	model := ui.NewModel(sessions, reporter)

	opts := []tea.ProgramOption{}
	if !reporter.Enabled() {
		opts = append(opts, tea.WithAltScreen())
	}

	if _, err := tea.NewProgram(model, opts...).Run(); err != nil {
		log.Fatalf("run program: %v", err)
	}
}
