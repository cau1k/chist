package history

const (
	DefaultHistoryFile = "history.jsonl"
	DisplayTimeFormat  = "2006-01-02 15:04"

	scannerMaxBuffer = 8 * 1024 * 1024 // 8MiB per line
	sessionsDirName  = "sessions"
)
