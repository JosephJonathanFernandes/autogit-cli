---
trigger: glob
globs:
  - "internal/git/**/*.go"
  - "internal/runner/**/*.go"
---

# Git Safety Rules (`internal/git`, `internal/runner`)

- Execute all Git commands through `runGitInDir` / `r.run` so `GIT_TERMINAL_PROMPT=0` and `LC_ALL=C` are always set.
- Parse machine-readable output with NUL-delimited flags (`git status --porcelain=v1 -z --untracked-files=all`, `git diff --cached --name-status -z`, `git diff --cached --numstat -z`) to handle spaces, renames, and Windows paths safely.
- Chunk `git add -- <paths...>` and unstage operations by `stageBatchSize` (50 paths) to stay within Windows command-line length limits.
- Keep `PreviewEligible` and `StageEligible` sharing one code path so `--dry-run` never drifts from real staging behavior.
- For rolling back AutoGit's own staging (declined confirmation or failed pre-commit check), use `UnstageFiles` (`git reset HEAD --` when commits exist, `git rm --cached --quiet --` on unborn HEAD) — never modify working tree files.
- Return typed sentinel/struct errors (`ErrUserStagedChanges`, `ErrMergeConflicts`, `ErrProtectedBranch`, `ErrNothingToCommit`, `ErrCommitAlreadyPushed`, `ErrRunnerPaused`, `*PushError`) so callers handle pause/retry/notification logic accurately.
- Retry only `PushError.Retryable == true` (transient network errors) with bounded exponential backoff (`BaseDelay`, `MaxDelay`, context-aware timer). Never retry auth failures, missing remotes, or non-fast-forward rejections.
- Pre-commit checks in `internal/runner/checks.go` must run with per-command timeouts and unstage files on failure without altering working tree contents.
