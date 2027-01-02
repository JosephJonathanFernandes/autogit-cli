# Changelog

All notable changes to `autogit-cli` are documented in this file.

## [1.5.0] - 2027-01-02
- Added `autogit memory pick [--pins] [-n] [--repo]` interactive command picker (prints selection; never auto-executes).
- Added Scoop (`packaging/scoop/autogit.json`) and Homebrew (`packaging/homebrew/autogit.rb`) distribution manifests.

## [1.4.0] - 2027-01-02
- Added `autogit memory branches [--repo] [--json]` (`ListBranchSummaries`) for per-branch command activity.
- Added `--since <duration|date>` filtering to `autogit memory top`.
- Added `autogit config reset [--yes]` to restore `.autogit.json` to safe defaults.

## [1.3.0] - 2027-01-02
- Added `autogit memory failed` (`FailedOnly` filter in `memory.ListOptions`) to inspect recent non-zero exit commands.
- Added `autogit logs --since <duration|date>` time-window filtering.
- Added `autogit ignore --list` to inspect `.autogitignore` patterns without modifying the file.

## [1.2.0] - 2027-01-02
- Added `autogit memory trends [--days <n>] [--repo] [--json]` for daily command activity summaries.
- Added `autogit config validate [--json]` for non-destructive `.autogit.json` validation in scripts and CI.
- Added `--grep <text>` subject filtering to `autogit history`.

## [1.1.0] - 2026-12-31
- Added `autogit diff [--staged]` for read-only working tree and index diff summaries.
- Added `--grep <text>` and `--json` flags to `autogit logs`.
- Added `autogit memory workflows export <name> [--format shell|json]` (read-only) and `autogit memory shell-status --all`.

## [1.0.0] - 2026-12-30
- Added `--since <duration|date>` (`24h`, `7d`, `YYYY-MM-DD`) time-window filtering to `autogit memory recent` and `autogit memory search`.
- Added `autogit memory gc` (`--dry-run`, `--yes`, `--json`) to clean up orphan repository records whose directories no longer exist on disk.
- Added `autogit version --json` for full JSON parity across CLI inspection commands.

## [0.9.0] - 2026-12-29
- Added explicit cross-repo opt-in search (`autogit memory search <query> --all-repos`) and global summary (`autogit memory overview`).
- Added `autogit memory privacy-test <command>` to dry-run secret redaction and exclusion patterns without writing to SQLite.
- Added `autogit status --files` (and `files` field in `status --json`) for read-only file-by-file working tree inspection.

## [0.8.0] - 2026-12-29
- Added `autogit memory insights` (slowest commands, failure hotspots, hourly activity distribution) with `--json` support.
- Added `autogit memory compact` (`PRAGMA wal_checkpoint(TRUNCATE)`, `VACUUM`, `PRAGMA optimize`) and `autogit memory check --repair` (safe `.corrupt.<timestamp>` backup + fresh DB re-init).
- Added `--json` structured output parity across `history`, `stats`, `config`, and `dashboard`.

## [0.7.0] - 2026-12-28
- Added `.gitattributes` to enforce consistent cross-platform LF line endings across Go, shell, YAML, Markdown, and JSON files.
- Added RepoMemory command bookmarks/pins (`command_pins` table via migration v3, `autogit memory pin` / `unpin` / `pins`).
- Added RepoMemory session timeline (`autogit memory sessions`, `autogit memory recent --session <id>`).
- Added `--json` structured output mode for `status`, `doctor`, and RepoMemory query commands (`recent`, `search`, `top`, `stats`, `repos`, `show`, `pins`, `sessions`).

## [0.6.0] - 2026-12-28
- Added cross-platform GitHub Actions CI (`windows-latest`, `ubuntu-latest`, `macos-latest`) in `.github/workflows/ci.yml` and automated release archive workflow in `.github/workflows/release.yml`.
- Added `autogit memory import <file.json>` (with deduplication and privacy sanitization) and `autogit memory relocate` (`--candidates`, `--id`, `--to`) CLI subcommands.
- Added `autogit completion <powershell|bash|zsh>` tab-completion script generator.
- Added read-only RepoMemory health check (DB integrity, FTS5, pause state) to `autogit doctor` (never initializes `memory.db`).

## [0.5.0] - 2026-12-28

Adds optional, isolated **RepoMemory** (`M1`–`M6`) — local-only SQLite command history, shell capture hooks, repo-scoped search/analytics, deterministic workflow discovery, privacy/retention/recovery controls, and coexistence with AutoGit Core.

### M6 — Advanced Retrieval, Shell Prep & Documentation
- Added deterministic relevance ranking (`--rank`) and local stop-word/synonym natural-language expansion (`--nl`) to `autogit memory search`.
- Added prepared Bash (`PROMPT_COMMAND`) and Zsh (`precmd`) hook templates with `--shell powershell|bash|zsh` support on `install-shell`, `uninstall-shell`, and `shell-status`.
- Added `TestWatcherAndRepoMemoryCoexistence` verifying simultaneous AutoGit watch/commit/push and RepoMemory ingestion without leaking DB files into the repository.
- Updated `README.md`, `.autogit.example.json`, `AGENTS.md`, and added `CHANGELOG.md`.

### M5 — Security, Privacy, Retention, Pause/Resume & Recovery
- Added `internal/memory/privacy.go` with custom exclusions (`re:`, glob, substring), secret redaction (`[REDACTED]`), and full sensitive-command exclusion (`memory.privacy.exclude_sensitive`).
- Added age-based pruning (`internal/memory/retention.go`, `autogit memory prune`), independent capture pause/resume (`internal/memory/pause.go`, `autogit memory pause` / `resume`), and SQLite integrity/FTS5 rebuild/corrupt DB backup recovery (`internal/memory/recovery.go`, `autogit memory check`).

### M4 — Deterministic Workflow Discovery & Named Workflows
- Added `internal/memory/workflow.go` detecting recurring command sequences strictly per repository with session, temporal-gap, exit-code, subsumption, and keyword category logic.
- Added `autogit memory workflows` (`discover`, `list`, `show`, `create`, `rename`, `delete`; strictly informational, never auto-executed).

### M3 — CLI Query & Management Commands
- Added repo-scoped `search` (FTS5 with safe quoting + `LIKE` fallback), `top`, `stats`, `repos`, and `clear` APIs in `internal/memory/`.
- Added `autogit memory recent`, `search`, `top`, `stats`, `repos`, `show`, `clear`, and `export` (with `--preview`, JSON, text, and `--out`).
- Fixed `RepositoryStats()` session counting to query `COUNT(DISTINCT session_id)` from `commands` so switching repos inside one terminal session stays accurate.

### M2 — PowerShell Capture & Shell Integration
- Added `internal/shell/` with embedded Windows PowerShell 5.1 / 7+ prompt hook preserving `$?` and `$LASTEXITCODE`, base64 UTF-8 transfer, fast `.git` check, self-capture skip, and bounded `3000ms` timeout.
- Added `autogit memory install-shell`, `uninstall-shell`, `shell-status`, and internal `capture` subcommands.

### M1 — Storage Foundation
- Added pure-Go SQLite driver (`modernc.org/sqlite v1.64.0`) and disabled-by-default `MemoryConfig` in `internal/config/`.
- Added `internal/memory/` with versioned migrations, optional probed FTS5 virtual table + triggers, canonical Windows/Unix repo identity, worktree isolation, non-merging relocation candidate detection, and transactional ingestion.

## [0.4.0]
- Added smart init presets (`go`, `node`, `python`, `strict`), oversized file guard (`max_file_size_mb`), timed pause/resume, safe unpushed `undo`, `ff-only` `sync` / `pull_before_push`, and `history`.

## [0.1.0] – [0.3.0]
- Core Git operations, debounced recursive `fsnotify` watcher, Conventional Commits + opt-in metadata-only AI generator, pre-commit checks, rotating logger/stats, notifications, daemon mode, `doctor`, multi-repo registry, and `dashboard`.
