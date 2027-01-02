# AutoGit

[![CI](https://github.com/JosephJonathanFernandes/autogit-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/JosephJonathanFernandes/autogit-cli/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/go-1.27+-00ADD8?logo=go)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

**AutoGit** is a lightweight, safety-first Go CLI that watches Git repositories, skips secrets and oversized files, runs optional pre-commit checks, generates Conventional Commit messages, commits, and pushes automatically — paired with **RepoMemory**, an optional local-only SQLite command history and workflow assistant.

Works on **Windows 11**, **Linux**, and **macOS** — with zero Node.js, Python, or Bash runtime dependencies.

## Features (v1.5.0)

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
| `autogit status [--json] [--files]` | Show Git version, repo root, branch, remotes, runner/pause state, counts, and optional file breakdown |
| `autogit run [--confirm] [--dry-run]` | Manually trigger one cycle (or preview without modifying Git state) |
| `autogit undo` | Safely undo the latest unpushed local commit (keeps file edits) |
| `autogit sync` | Fetch remote, report ahead/behind, fast-forward pull if behind, push if ahead |
| `autogit history [-n count] [--grep <text>] [--json]` | Display recent commits annotated with `[pushed]` or `[local]` |
| `autogit diff [--staged]` | Show read-only working tree (or staged index) diff summary |
| `autogit logs [-n count] [--grep <text>] [--since <dur\|date>] [--json]` | Display recent lines from `.git/autogit/autogit.log` (default: 50) |
| `autogit stats [--json]` | Summarize commits, pushes, push failures, pauses, skipped sensitive files, and errors |
| `autogit config [--json] \| [validate [--json]] \| [reset [--yes]] \| [set <key> <value>]` | Display, validate, reset, or update `.autogit.json` settings |
| `autogit ignore [--list] <pattern> [pattern...]` | Append deduplicated pattern(s) to `.autogitignore` or list them |
| `autogit doctor [--json]` | Run preflight `[PASS]` / `[WARN]` / `[FAIL]` health checks |
| `autogit repos <add\|remove\|list\|start-all\|stop-all> [path]` | Manage tracked repositories in `~/.autogit/repos.json` (`AUTOGIT_HOME` overrides location) |
| `autogit dashboard [--refresh seconds] [--json]` | Show aligned status table across all registered repositories |
| `autogit memory <subcommand>` | Optional repo-scoped terminal command memory (see below) |
| `autogit completion <powershell\|bash\|zsh>` | Generate shell tab-completion script |
| `autogit version` | Display the AutoGit version |

## RepoMemory (Optional)

**RepoMemory** is an optional, local-only SQLite command memory subsystem stored outside your repositories at `~/.autogit/memory.db` (`AUTOGIT_HOME` overrides location). It is completely independent of AutoGit's watch/commit/push runner and **disabled by default** in `.autogit.json`.

### Setup (PowerShell)

```powershell
# Install the PowerShell capture hook (idempotent; preserves existing profile content)
autogit memory install-shell
autogit memory shell-status

# Remove safely at any time
autogit memory uninstall-shell
```

To also prepare Bash or Zsh hooks (preview / profile-tested; not yet live-tested on Windows):

```bash
autogit memory install-shell --shell bash
autogit memory install-shell --shell zsh
```

### Usage Examples

```powershell
autogit memory recent -n 20
autogit memory recent --success --branch main
autogit memory search docker --repo autogit
autogit memory search "how do i run tests" --nl
autogit memory search "go test" --rank
autogit memory top -n 10
autogit memory stats
autogit memory repos
autogit memory show 42
autogit memory workflows discover
autogit memory workflows create release --ids 10,11 --desc "test and build"
autogit memory export --preview
autogit memory export --format json --out history.json
autogit memory pause --for 30m --reason "entering credentials"
autogit memory resume
autogit memory prune --days 30
autogit memory check --rebuild-fts
autogit memory clear --yes
```

### RepoMemory Commands

| Command | Description |
| :--- | :--- |
| `autogit memory recent [-n] [--success] [--branch] [--since] [--repo]` | Show recent commands for the current Git repo |
| `autogit memory failed [-n] [--branch] [--since] [--repo] [--json]` | Show recent failed commands (`exit_code != 0`) for the current Git repo |
| `autogit memory search <query> [-n] [--success] [--branch] [--repo \| --all-repos] [--rank] [--nl]` | FTS5 + `LIKE` fallback search with optional cross-repo opt-in, ranking, and local NL expansion |
| `autogit memory top [-n] [--success] [--branch] [--since] [--repo]` | Most frequently run commands with success/fail counts and avg duration |
| `autogit memory stats [--repo]` | Aggregate counts, unique commands, sessions, and top branches |
| `autogit memory repos` | List all tracked repositories and command counts |
| `autogit memory show <id> [--repo] [--json]` | Display full details for a command ID (strictly repo-scoped) |
| `autogit memory pick [--pins] [-n] [--repo]` | Interactively pick a recent or pinned command to print (never auto-executes) |
| `autogit memory pin <id> [--label <text>] [--note <text>] [--repo]` | Bookmark an important command inside the current repo |
| `autogit memory unpin <id> [--repo]` | Remove a command bookmark |
| `autogit memory pins [--repo] [--json]` | List bookmarked commands for the current repo |
| `autogit memory sessions [-n] [--repo] [--json]` | List terminal sessions and command counts for the current repo |
| `autogit memory branches [--repo] [--json]` | List Git branches seen in command history with success/fail counts |
| `autogit memory insights [-n] [--repo] [--json]` | Show slowest commands, failure hotspots, and peak activity hours |
| `autogit memory trends [--days <n>] [--repo] [--json]` | Show daily command activity breakdown over the past N days |
| `autogit memory compact [--json]` | Checkpoint WAL, `VACUUM`, and optimize `memory.db` |
| `autogit memory overview [-n] [--json]` | Show global RepoMemory summary across all tracked repositories |
| `autogit memory privacy-test <cmd> [--json]` | Dry-run secret redaction and exclusion rules without writing to SQLite |
| `autogit memory gc [--dry-run] [--yes] [--json]` | Remove tracked repository records whose directories no longer exist on disk |
| `autogit memory clear [--repo] [--yes / -y]` | Delete stored commands for one repository |
| `autogit memory export [--repo] [--format json\|text] [--limit] [--out] [--preview]` | Export or preview repository history |
| `autogit memory import <file.json> [--repo <path>]` | Import commands from a JSON export into a repo (deduplicates & redacts) |
| `autogit memory relocate [--candidates] [--id <id>] [--to <path>]` | Inspect relocation candidates or explicitly relocate a tracked repo record |
| `autogit memory workflows <discover\|list\|show\|create\|rename\|delete>` | Discover recurring sequences and manage named workflows (never auto-executed) |
| `autogit memory pause [--for <dur>] [--reason <text>]` / `resume` | Pause or resume capture via `~/.autogit/memory.paused.json` |
| `autogit memory prune [--days <n>] [--repo] [--all]` | Delete commands older than N days |
| `autogit memory check [--rebuild-fts] [--repair]` | Run `PRAGMA quick_check`, inspect schema/FTS5/pause state, optionally rebuild or repair |
| `autogit memory install-shell\|uninstall-shell\|shell-status [--shell powershell\|bash\|zsh]` | Manage idempotent shell capture hooks |

### Privacy, Security & Limitations

- **Local-only:** No cloud sync, telemetry, external API calls, terminal output capture, stdin capture, or automatic command execution.
- **Secret handling:** `memory.privacy.redact_secrets` (`true` by default) redacts detected secrets to `[REDACTED]`; set `memory.privacy.exclude_sensitive: true` to drop sensitive commands completely. Regex redaction is defense-in-depth, not a complete security guarantee — use `exclude_patterns` or `autogit memory pause` during sensitive sessions.
- **Repository isolation:** Keyed by canonical `git rev-parse --show-toplevel` path (separate worktrees stay isolated; shared remote clones are never auto-merged; running outside a Git repo without `--repo` never falls back to global history).
- **Shell limitations:** Windows PowerShell 5.1 hook behavior (exit status, `$LASTEXITCODE` preservation, deduplication, failure isolation) is verified via automated integration tests. PowerShell 7 (`pwsh`), Bash, and Zsh hook templates are prepared and profile-install tested, pending live interactive verification on their respective shells.
- **Troubleshooting:**
  - Hook not capturing: run `autogit memory shell-status` (check `Hook installed`, `Script path`, and `Capture paused`), verify you are inside a Git repo, and confirm `AUTOGIT_MEMORY_DISABLED` is not `1`.
  - Database errors: run `autogit memory check --rebuild-fts` to verify SQLite integrity.

### Shell Tab Completion

```powershell
# PowerShell (add to $PROFILE for persistence)
autogit completion powershell | Out-String | Invoke-Expression
```

```bash
# Bash
eval "$(autogit completion bash)"

# Zsh
eval "$(autogit completion zsh)"
```

## Running Tests

```powershell
gofmt -l .
go vet ./...
go test -v ./...
go build -o autogit.exe ./cmd/autogit
```

## License

MIT — see [LICENSE](LICENSE).
