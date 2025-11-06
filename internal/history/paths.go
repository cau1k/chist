package history

import (
	"os"
	"path/filepath"
)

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
