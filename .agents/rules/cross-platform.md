---
trigger: glob
globs:
  - "**/*_windows.go"
  - "**/*_unix.go"
  - "internal/watcher/**/*.go"
  - "internal/cli/daemon_*.go"
---

# Cross-Platform Compatibility Rules

- Pair every Windows implementation (`//go:build windows`) with a matching non-Windows implementation (`//go:build !windows`) exporting identical function signatures:
  - `internal/runner/process_windows.go` ↔ `process_unix.go`
  - `internal/cli/daemon_windows.go` ↔ `daemon_unix.go`
  - `internal/notify/desktop_windows.go` ↔ `desktop_unix.go`
- Never assume Bash or POSIX utilities exist on Windows 11. Use `cmd /C` on Windows and `sh -c` on Unix where shell invocation is genuinely required (e.g., `internal/runner/checks.go`).
- Normalize repository-relative paths with `filepath.ToSlash` before pattern matching, sorting, deduplicating, or passing to Git; convert back with `filepath.FromSlash` when joining local filesystem paths.
- In `internal/watcher/watcher.go`, keep `Pause()`/`Resume()` suppressing event batching while Git commands execute, while still attaching watches to newly created subdirectories.
- Handle transient OS directory-watch errors via `onError` callback rather than crashing the watcher loop.
- Escape XML and quote single-quoted PowerShell strings safely in `internal/notify/desktop_windows.go` and invoke PowerShell with `-NoProfile -NonInteractive -WindowStyle Hidden`.
