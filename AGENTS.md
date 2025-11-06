## Contributor Guidelines

### Brief idea of the projects

- Easily view and search through the historical chats of the current $CODEX_HOME directory.
- You can view how codex stores history in ~/playground/codex-and-friends/codex
- Build with Go and [bubbletea](https://github.com/charmbracelet/bubbletea)
- Simple ui
- Extensibility to ingest into an sqlite/embedded database for semantic search - low priority and out of scope for now
- CLEAN user interface. easily navigable. simple state management. easy to extend.
- use Nia MCP to check docs

### Implementation Notes

- Session metadata comes from `internal/history/session.go`; full transcripts are generated lazily via the `Session.Content()` accessor to keep startup fast.
- `Session.CWD` is inferred opportunistically from log messages containing `cwd:`/`workdir:` (see `detectCWD`); adjust the heuristics there if Codex changes its logging format.
- Individual session logs load asynchronously when selected (see `internal/ui/model.go`). Avoid reintroducing blocking calls inside `syncContent` or the loader commands.
- The `--timings` flag (handled in `cmd/chist/main.go`) emits aggregated timing data to stderr and skips the alt-screen. Keep new timing hooks lightweight.
- TUI key bindings: `b` toggles hidden tool/reasoning blocks, `/` enters filter mode, `c` copies the selected session ID to the clipboard, `q` exits when not filtering. Update the inline help string if keys change.
- Chat bodies render through `internal/ui/markdown.go` using Glamour with memoized width. Touch width logic carefully to avoid rebuilding renderers on every frame.

### Developer Workflow

- Creating long-running processes (tests aside) must go through tmux per AGENTS instructions; do not start `pnpm run dev` etc. outside tmux.
- Prefer `rg`, `fd`, and `ast-grep` for navigation. The repo has no generated code; keep gofmt/go test clean.
