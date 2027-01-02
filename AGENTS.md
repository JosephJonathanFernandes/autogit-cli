# AGENTS.md — autogit-cli

Single-module Go CLI (`module autogit`, `go 1.27.5`, currently `v1.5.0`) that watches Git repositories, stages eligible changes, runs optional pre-commit checks, generates Conventional Commit messages, commits, and pushes automatically.

Keep dependencies minimal: Go standard library + `github.com/fsnotify/fsnotify v1.10.1` + `modernc.org/sqlite v1.64.0` (pure-Go SQLite for optional RepoMemory). Do not add Node.js, Python, Bash, or external CLI runtime requirements.

## Exact Commands

```powershell
# Format check / auto-format
gofmt -l .
gofmt -w .

# Static analysis (no external linter or Makefile in this repo)
go vet ./...

# Tests (all packages / single package)
go test -v ./...
go test -v ./internal/<pkg>

# Build
go build -o autogit.exe ./cmd/autogit   # Windows
go build -o autogit ./cmd/autogit       # Linux / macOS
go install ./cmd/autogit
```

On Windows shells where `go` is not yet in `PATH`, prepend `C:\Program Files\Go\bin`.

## Repository Map

- `cmd/autogit/main.go` — thin entry point delegating to `internal/cli.Execute`.
- `internal/cli/` — subcommands (`init`, `start`, `stop`, `pause`, `resume`, `status`, `run`, `undo`, `sync`, `history`, `logs`, `stats`, `config`, `ignore`, `doctor`, `repos`, `dashboard`, `memory`, `completion`, `version`, `help`) and detached daemon helpers (`daemon_windows.go`, `daemon_unix.go`).
- `internal/config/` — `.autogit.json` schema, defaults, validation (`config.go`), `config set` updater (`set.go`), and `init --preset` templates (`presets.go`).
- `internal/git/` — `os/exec` Git wrapper (`repository.go`), `.autogitignore` loader/appender (`ignore.go`), safe preview/staging (`staging.go`), diff summary/commit/undo (`commit.go`), push classification/retry/sync/history (`push.go`).
- `internal/message/` — `Generator` interface, deterministic Conventional Commits + templates (`generator.go`), and opt-in metadata-only AI generator with fallback (`ai.go`).
- `internal/watcher/` — recursive debounced `fsnotify` watcher with `MaxWait` flush and `Pause()`/`Resume()`.
- `internal/logger/` — timestamped logger writing to `.git/autogit/autogit.log` with 5 MB rotation (`.1`) and `ComputeStats`.
- `internal/notify/` — event-filtered webhook and native desktop notifiers (`desktop_windows.go`, `desktop_unix.go`).
- `internal/registry/` — persistent multi-repo registry (`~/.autogit/repos.json`, overridable via `AUTOGIT_HOME`).
- `internal/memory/` — optional, isolated RepoMemory SQLite store (`~/.autogit/memory.db`), migrations, FTS5/LIKE/ranked/NL search, workflow discovery, privacy redaction/exclusion, retention, pause state, and DB recovery.
- `internal/shell/` — embedded PowerShell (5.1/7+), Bash, and Zsh capture hooks with idempotent managed-block profile install/uninstall/status.
- `internal/runner/` — cycle orchestration, PID lock, pause state, stop sentinel, process liveness (`process_windows.go`, `process_unix.go`), and pre-commit checks (`checks.go`).
- `tests/integration_test.go` — end-to-end watch→commit→push→stop and safety-invariant tests.
- `.github/workflows/` — cross-platform CI (`ci.yml`) and tagged release archive publishing (`release.yml`).
- `.autogit.example.json` — canonical sample config mirroring `config.Default()`.

## Critical Safety Invariants

- Never run `git reset --hard`, `git clean`, or `git push --force` anywhere in production code.
- Never run blind `git add .` or `git add -A`; always stage explicit eligible paths via `git add -- <paths...>`.
- Never commit existing user-staged changes, merge conflicts, or commits on `protected_branches`; pause instead.
- Never rewrite already-pushed shared history (`UndoLastCommit` must verify `!IsHeadPushed` first).
- Never auto-stage files matching `.gitignore`, `.autogitignore`, `ignore`, `sensitive_patterns`, or `max_file_size_mb`.
- Never store Git credentials or AI API keys in `.autogit.json` (read AI tokens only from `os.Getenv(cfg.AI.APIKeyEnv)`).
- Never send raw file contents or code diffs to AI endpoints — only sanitized file path, status, and line-count metadata.
- Never run destructive tests against this repository; always use `t.TempDir()`.

## Environment & Repo Gotchas

- Runtime state (`autogit.log`, `autogit.log.1`, `daemon.log`, `runner.pid`, `paused.json`, `stop`) lives inside `.git/autogit/` so the working tree stays clean and watcher loops cannot trigger.
- `.gitignore` anchors `/autogit` and `/autogit.exe` to repo root — keep the leading `/` so `cmd/autogit/` stays tracked.
- `internal/git` passes `GIT_TERMINAL_PROMPT=0` and `LC_ALL=C` to Git so non-interactive runs never hang and stderr classification stays deterministic.
- `autogit` has no external YAML/TOML/CLI framework — keep dependencies minimal and stdlib-based.
- When adding config keys, CLI commands, or cutting a release, follow the corresponding workflow under `.agents/skills/`.
