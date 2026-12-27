---
description: Audit internal/git, internal/runner (or $ARGUMENTS) for forbidden Git flags, staging bypasses, or credential leaks.
agent: reviewer
---

Target scope: `$ARGUMENTS` (if empty, audit `internal/git`, `internal/runner`, and `internal/message`).

Inspect the target files for:
1. Forbidden commands/flags: `reset --hard`, `git clean`, `push --force`, `push -f`, `add .`, `add -A`.
2. Direct `os/exec.Command("git", ...)` calls bypassing `runGitInDir` / `r.run` (missing `GIT_TERMINAL_PROMPT=0` or `LC_ALL=C`).
3. Code paths that could stage ignored, sensitive, oversized, outside-root, or user-staged files.
4. Any code sending raw source contents/diffs or persisting secrets/API keys.
5. `UndoLastCommit` or reset paths that fail to check `!IsHeadPushed`.

Report every finding with exact `path:line` and severity, or explicitly state that the audited scope is clean.
