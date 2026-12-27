# AutoGit

**AutoGit** is a lightweight, safety-first Go CLI that watches Git repositories, stages eligible changes, runs optional pre-commit checks, generates Conventional Commit messages, commits, and pushes automatically.

Works on **Windows 11**, **Linux**, and **macOS** — with zero Node.js, Python, or Bash runtime dependencies.

## Features (v0.3.0)

- **Recursive File Watching**: Powered by `fsnotify`, automatically tracks newly created subdirectories, modifications, deletions, and renames.
- **Configurable Batching**: `debounce_seconds` plus optional `max_wait_seconds` (forces a flush during continuous edits) and `min_commit_interval_seconds` (cooldown between commits).
- **Protected Branches Guard**: Configure `protected_branches` (exact names or globs like `release/*`) to pause automated commits on sensitive branches.
- **Pre-Commit Safety Checks**: Optional `checks.commands` run after staging; any failure or timeout safely unstages files without touching your working tree.
- **`.autogitignore` Support**: Automatically loads `.autogitignore` and adds patterns easily with `autogit ignore <pattern...>`.
- **Dry-Run Preview**: `autogit run --dry-run` shows eligible files, skipped sensitive/ignored files, and the generated commit message without touching Git state.
- **Background Daemon Mode**: `autogit start --daemon` (or `-d`) runs detached on Windows, Linux, and macOS, with clean shutdown via `autogit stop`.
- **Log Rotation & Activity Stats**: Automatically rotates `.git/autogit/autogit.log` at 5 MB (`autogit.log.1`) and summarizes activity with `autogit stats`.
- **Preflight Diagnostics**: `autogit doctor` checks Git, identity, branch protection, config validity, remote, `.autogitignore`, working tree state, and PID locks.
- **Config Setter**: Update and validate settings directly with `autogit config set <key> <value>`.
- **Commit Templates & Opt-In AI Generator**: Local Conventional Commits by default, optional `commit_template` placeholders, and opt-in Ollama/OpenAI-compatible metadata-only generation with automatic deterministic fallback.
- **Desktop Notifications & Webhooks**: Optional native Windows toast / macOS `osascript` / Linux `notify-send` notifications and JSON HTTP webhooks.
- **Multi-Repository Registry & Dashboard**: Manage multiple repos via `autogit repos` and inspect them live with `autogit dashboard`.
- **Safe Pushing with Retry**: Never force pushes, rebases, or resets. Retries transient network errors with bounded exponential backoff and preserves local commits on failure.

## Safety Guarantees

AutoGit **never**:
- Runs `git reset --hard` or `git clean`
- Force pushes (`git push --force`)
- Overwrites, discards, or commits existing user-staged changes
- Auto-stages `.env`, private keys (`*.pem`, `*.key`, `id_rsa`, `id_ed25519`), or files matching `sensitive_patterns`
- Creates empty commits
- Stores Git credentials or AI API keys in `.autogit.json` (AI keys are read only from `ai.api_key_env`)
- Sends source code or diffs to any AI API (only sanitized file path, status, and line-count metadata)
- Runs concurrent/duplicate commit cycles

## Requirements

- **Go** (1.22+ recommended)
- **Git** (Git for Windows on Windows 11)

## Installation (Windows 11 / PowerShell)

```powershell
cd C:\Users\Joseph\Desktop\projects\autogit
go build -o autogit.exe ./cmd/autogit
```

Optionally install globally:

```powershell
go install ./cmd/autogit
```

### Linux / macOS

```bash
go build -o autogit ./cmd/autogit
```

## PowerShell Usage Examples

```powershell
cd C:\path\to\your-project

autogit init
autogit doctor
autogit config set protected_branches "main,release/*"
autogit ignore "scratch/" "*.bak"
autogit run --dry-run

autogit start --daemon
autogit status
autogit stats
autogit logs -n 30
autogit stop

# Multi-repo dashboard
autogit repos add C:\path\to\repo-a
autogit repos add C:\path\to\repo-b
autogit dashboard --refresh 5
autogit repos start-all
autogit repos stop-all
```

## CLI Commands

| Command | Description |
| :--- | :--- |
| `autogit init [--force]` | Create `.autogit.json` with safe defaults in the current Git project |
| `autogit start [--confirm] [--daemon / -d]` | Start watching files in foreground or detached background mode |
| `autogit stop` | Signal a running watcher to exit cleanly via `.git/autogit/stop` |
| `autogit status` | Show Git version, repo root, branch, remotes, runner state, ignore file, and working tree counts |
| `autogit run [--confirm] [--dry-run]` | Manually trigger one cycle (or preview without modifying Git state) |
| `autogit logs [-n count]` | Display recent lines from `.git/autogit/autogit.log` (default: 50) |
| `autogit stats` | Summarize commits, pushes, push failures, pauses, skipped sensitive files, and errors |
| `autogit config [set <key> <value>]` | Display configuration/docs or update and validate a setting |
| `autogit ignore <pattern> [pattern...]` | Append deduplicated pattern(s) to `.autogitignore` |
| `autogit doctor` | Run preflight `[PASS]` / `[WARN]` / `[FAIL]` health checks |
| `autogit repos <add\|remove\|list\|start-all\|stop-all> [path]` | Manage tracked repositories in `~/.autogit/repos.json` (`AUTOGIT_HOME` overrides location) |
| `autogit dashboard [--refresh seconds]` | Show aligned status table across all registered repositories |
| `autogit version` | Display the AutoGit version |

## Configuration (`.autogit.json`)

See [`.autogit.example.json`](.autogit.example.json) for the full configuration schema.

### Protected Branches & Pre-Commit Checks
```json
{
  "protected_branches": ["main", "release/*"],
  "checks": {
    "enabled": true,
    "commands": ["go vet ./...", "go test ./..."],
    "timeout_seconds": 60
  }
}
```

### Commit Template Placeholders
When `commit_template` is set: `{prefix}`, `{type}`, `{scope}`, `{scope_parens}`, `{subject}`, `{files_count}`.

### Opt-In AI Commit Messages
Set `"ai.enabled": true` with `"provider"` (`"ollama"` or `"openai_compatible"`), `"endpoint"`, `"model"`, and optional `"api_key_env"`. Only file path/status/line-count metadata is sent; failures fall back automatically to deterministic generation.

## Architecture

```text
autogit/
├── cmd/autogit/main.go             # CLI entry point
├── internal/
│   ├── cli/                        # Commands, daemon helpers, doctor & dashboard
│   ├── config/                     # JSON config, validation & `config set`
│   ├── git/                        # Repository, branch guard, .autogitignore, staging, preview, commit & push retry
│   ├── logger/                     # Rotating timestamped logger & stats parser
│   ├── message/                    # Deterministic, template & opt-in AI generators
│   ├── notify/                     # Desktop notifications & webhook hooks
│   ├── registry/                   # Multi-repository registry & status inspection
│   ├── runner/                     # Cycle orchestration, pre-commit checks, PID lock & graceful stop
│   └── watcher/                    # Recursive debounced + max-wait fsnotify watcher
├── tests/integration_test.go       # End-to-end temp-repo integration tests
├── .autogit.example.json
├── .gitignore
├── go.mod
├── LICENSE
└── README.md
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
