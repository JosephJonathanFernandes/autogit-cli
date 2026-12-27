---
name: verify-and-release
description: >-
  Run full formatting, vetting, tests, build, CLI smoke checks, and phased
  Git commit/push for a new AutoGit version. Use when finalizing a milestone,
  preparing a release, or validating repository readiness before pushing.
---

# Verify and Release

Follow this sequence before declaring a milestone complete or pushing to `origin/main`.

## Steps

1. Confirm version and docs match the changes:
   - Bump `const Version = "vX.Y.Z"` in `internal/cli/cli.go`.
   - Check `.autogit.example.json` matches `config.Default()` in `internal/config/config.go`.
   - Check `README.md` reflects the new version, commands, and configuration fields.
2. Run formatting, vet, and tests:
   ```powershell
   gofmt -w .
   gofmt -l .
   go vet ./...
   go test -v ./...
   ```
   Stop and fix any failure before building. Note: full test runs take ~2–4 minutes on Windows because `internal/git`, `internal/runner`, `internal/cli`, and `tests/integration_test.go` spin up real temp Git repos.
3. Build the executable:
   ```powershell
   go build -o autogit.exe ./cmd/autogit
   ```
4. Smoke-test the built binary against this repository (read-only commands only):
   ```powershell
   .\autogit.exe version
   .\autogit.exe help
   .\autogit.exe history -n 5
   .\autogit.exe doctor
   ```
   Confirm `version` matches `cli.Version`, `doctor` reports `0 failure(s)`, and `git status` shows `autogit.exe` is ignored (not untracked).
5. Commit and push in logical phases (only after the user asks to commit/push):
   - Group related packages cleanly (e.g., `internal/config` + `internal/git`, `internal/runner` + `internal/registry`, `internal/cli` + docs).
   - Stage explicit paths with `git add -- <paths...>`, use Conventional Commit messages, and push to `origin main`.
   - Finish with `git status` and `git log -n 5 --oneline --stat`.
