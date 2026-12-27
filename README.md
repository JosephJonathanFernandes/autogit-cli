# AutoGit

**AutoGit** is a lightweight, safety-first Go CLI that watches Git repositories, skips secrets and oversized files, runs optional pre-commit checks, generates Conventional Commit messages, commits, and pushes automatically.

Works on **Windows 11**, **Linux**, and **macOS** — with zero Node.js, Python, or Bash runtime dependencies.

## Features (v0.4.0)

- **Smart Init Presets & Interactive Setup**: `autogit init --preset <go|node|python|strict>` or `autogit init --interactive` (`-i`).
- **Recursive File Watching**: Powered by `fsnotify`, automatically tracks newly created subdirectories, modifications, deletions, and renames.
- **Configurable Batching**: `debounce_seconds`, `max_wait_seconds` (flush during continuous edits), and `min_commit_interval_seconds` (cooldown between commits).
- **Oversized File Guard**: `max_file_size_mb` (default `50` MB; `0` disables) prevents accidental commits of huge binaries or dumps.
- **Temporary Pause & Resume**: `autogit pause [--for 30m] [--reason "..."]` and `autogit resume` (auto-expires timed pauses).
- **Safe Undo**: `autogit undo` safely undoes the latest **unpushed** local commit using `--mixed` reset (keeps all file edits intact) and refuses to touch already-pushed commits.
- **Safe Sync & History**: `autogit sync` fetches, reports ahead/behind, runs fast-forward-only pulls when behind, and pushes if ahead; `pull_before_push: "ff-only"` syncs automatically before pushing; `autogit history` lists recent commits marked `[pushed]` or `[local]`.
- **Protected Branches Guard**: `protected_branches` (exact names or globs like `release/*`) pauses automated commits on sensitive branches.
- **Pre-Commit Safety Checks**: Optional `checks.commands` run after staging; failures/timeouts unstage files safely without touching your working tree.
- **`.autogitignore` Support**: Automatically loads `.autogitignore` and adds patterns with `autogit ignore <pattern...>`.
- **Dry-Run Preview**: `autogit run --dry-run` previews eligible files, skipped sensitive/oversized/ignored files, and the generated commit message without touching Git state.
- **Background Daemon Mode**: `autogit start --daemon` (`-d`) runs detached on Windows, Linux, and macOS, stopped cleanly with `autogit stop`.
- **Log Rotation, Stats & Doctor**: Rotates `.git/autogit/autogit.log` at 5 MB (`autogit.log.1`), summarizes activity via `autogit stats`, and runs preflight checks via `autogit doctor`.
- **Config Setter**: Update and validate settings directly with `autogit config set <key> <value>`.
- **Commit Templates & Opt-In AI Generator**: Local Conventional Commits by default, `commit_template` placeholders, and opt-in Ollama/OpenAI-compatible metadata-only generation with automatic fallback.
- **Desktop Notifications & Webhooks**: Native Windows toast / macOS `osascript` / Linux `notify-send` notifications and JSON HTTP webhooks.
- **Multi-Repository Registry & Dashboard**: Manage multiple repos via `autogit repos` and inspect them live with `autogit dashboard`.

## Safety Guarantees

AutoGit **never**:
- Runs `git reset --hard` or `git clean`
- Force pushes (`git push --force`)
- Rewrites already-pushed shared history (`autogit undo` refuses pushed commits)
- Overwrites, discards, or commits existing user-staged changes
- Auto-stages `.env`, private keys (`*.pem`, `*.key`, `id_rsa`, `id_ed25519`), or files exceeding `max_file_size_mb`
- Creates empty commits
- Stores Git credentials or AI API keys in `.autogit.json`
- Sends source code or diffs to any AI API (only sanitized file path, status, and line-count metadata)

## Installation (Windows 11 / PowerShell)

```powershell
cd C:\Users\Joseph\Desktop\projects\autogit
go build -o autogit.exe ./cmd/autogit
```

Optionally install globally:

```powershell
go install ./cmd/autogit
```

## PowerShell Usage Examples

```powershell
cd C:\path\to\your-project

# Quick setup with a preset or interactive prompts
autogit init --preset go
autogit init --interactive --force

autogit doctor
autogit run --dry-run

# Pause while doing big experiments, then resume
autogit pause --for 30m --reason "refactoring auth"
autogit resume

# Undo the latest unpushed automated commit safely
autogit undo

# Sync safely (fetch + ff-only pull + push) and check history
autogit sync
autogit history -n 10

# Background daemon & multi-repo dashboard
autogit start --daemon
autogit status
autogit stats
autogit dashboard --refresh 5
autogit stop
```

## CLI Commands

| Command | Description |
| :--- | :--- |
| `autogit init [--force] [--preset <name>] [--interactive / -i]` | Create `.autogit.json` (`go`, `node`, `python`, `strict` presets) |
| `autogit start [--confirm] [--daemon / -d]` | Start watching files in foreground or detached background mode |
| `autogit stop` | Signal a running watcher to exit cleanly via `.git/autogit/stop` |
| `autogit pause [--for <dur>] [--reason <text>]` | Temporarily pause automated commits (auto-resumes if `--for` is set) |
| `autogit resume` | Resume automated commits after a pause |
| `autogit status` | Show Git version, repo root, branch, remotes, runner/pause state, and counts |
| `autogit run [--confirm] [--dry-run]` | Manually trigger one cycle (or preview without modifying Git state) |
| `autogit undo` | Safely undo the latest unpushed local commit (keeps file edits) |
| `autogit sync` | Fetch remote, report ahead/behind, fast-forward pull if behind, push if ahead |
| `autogit history [-n count]` | Display recent commits annotated with `[pushed]` or `[local]` |
| `autogit logs [-n count]` | Display recent lines from `.git/autogit/autogit.log` (default: 50) |
| `autogit stats` | Summarize commits, pushes, push failures, pauses, skipped sensitive files, and errors |
| `autogit config [set <key> <value>]` | Display configuration/docs or update and validate a setting |
| `autogit ignore <pattern> [pattern...]` | Append deduplicated pattern(s) to `.autogitignore` |
| `autogit doctor` | Run preflight `[PASS]` / `[WARN]` / `[FAIL]` health checks |
| `autogit repos <add\|remove\|list\|start-all\|stop-all> [path]` | Manage tracked repositories in `~/.autogit/repos.json` (`AUTOGIT_HOME` overrides location) |
| `autogit dashboard [--refresh seconds]` | Show aligned status table across all registered repositories |
| `autogit version` | Display the AutoGit version |

## Running Tests

```powershell
gofmt -l .
go vet ./...
go test -v ./...
go build -o autogit.exe ./cmd/autogit
```

## License

MIT — see [LICENSE](LICENSE).
