---
description: Review currently staged Git changes against AutoGit safety invariants and Go conventions.
agent: reviewer
---

Review the staged changes below against `AGENTS.md` and `.agents/rules/` invariants.

### Staged status
!`git status --short`

### Staged diff
!`git diff --cached`

Check for destructive Git commands, staging/secret bypasses, privacy leaks in AI prompts, concurrency bugs, cross-platform mismatches, and missing tests. Order findings by severity with exact `path:line` references.
