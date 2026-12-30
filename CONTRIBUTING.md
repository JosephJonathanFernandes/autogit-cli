# Contributing to AutoGit

Thank you for contributing to **AutoGit (`autogit-cli`)**!

## Development Setup

- **Go:** `1.27.5` (or version specified in `go.mod`)
- **Git:** Git CLI installed on `PATH`
- **OS:** Windows 11, Linux, or macOS

## Verification Checklist

Run these commands before opening a pull request:

```powershell
gofmt -l .
go vet ./...
go test -v ./...
go build -o autogit.exe ./cmd/autogit
```

On Linux/macOS:

```bash
gofmt -l .
go vet ./...
go test -v ./...
go build -o autogit ./cmd/autogit
```

## Core Engineering Rules

1. **Safety first:** Never introduce `git reset --hard`, `git clean`, `git push --force`, or blind `git add .` / `git add -A`.
2. **Test isolation:** Always use `t.TempDir()` for Git repository tests; never run destructive tests against the working repository.
3. **Cross-platform parity:** Any OS-specific code must provide matching `*_windows.go` (`//go:build windows`) and `*_unix.go` (`//go:build !windows`) implementations.
4. **Minimal dependencies:** Keep external dependencies minimal and pure-Go.
5. **RepoMemory isolation:** Keep `internal/memory` and `internal/shell` decoupled from AutoGit's watch/commit/push runner.
