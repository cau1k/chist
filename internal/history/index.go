package history

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	sessionIndexOnce sync.Once
	sessionIndex     map[string]string
	sessionIndexErr  error
)

var ErrSessionLogNotFound = errors.New("session log not found")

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

		id, ok := extractSessionID(filepath.Base(path))
		if !ok {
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

const uuidLength = 36

func extractSessionID(filename string) (string, bool) {
	name := strings.TrimSuffix(filename, filepath.Ext(filename))
	if len(name) >= uuidLength {
		candidate := name[len(name)-uuidLength:]
		if looksLikeUUID(candidate) {
			return candidate, true
		}
	}

	parts := strings.Split(name, "-")
	if len(parts) >= 5 {
		candidate := strings.Join(parts[len(parts)-5:], "-")
		if len(candidate) == uuidLength && looksLikeUUID(candidate) {
			return candidate, true
		}
	}

	return "", false
}

func looksLikeUUID(candidate string) bool {
	if len(candidate) != uuidLength {
		return false
	}

	for i, r := range candidate {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !isHexDigit(r) {
				return false
			}
		}
	}

	return true
}

func isHexDigit(r rune) bool {
	return (r >= '0' && r <= '9') ||
		(r >= 'a' && r <= 'f') ||
		(r >= 'A' && r <= 'F')
}
