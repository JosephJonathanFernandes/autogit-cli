---
name: add-cli-command
description: >-
  Add a new subcommand or flag to the autogit CLI using the Go standard library
  `flag` package, with usage text, README entry, and CLI tests. Use when
  extending `autogit` with new commands or flags.
---

# Add a CLI Command

Keep all CLI parsing on the Go standard library (`flag.NewFlagSet`) with injected `Options{WorkDir, Stdin, Stdout, Stderr}` so every command stays directly unit-testable.

## Steps

1. Edit `internal/cli/cli.go`:
   - Add the command branch in `Execute()` (pass `opts.WorkDir`, `cmdArgs`, `stdin`, `stdout` as needed; never hardcode `os.Stdin`/`os.Stdout`/`os.Getwd()` inside handlers).
   - Update `printUsage()` with a concise one-line summary matching existing alignment.
   - Implement `cmd<Name>(...) error` using `flag.NewFlagSet("<name>", flag.ContinueOnError)` with `fs.SetOutput(io.Discard)`.
   - Reuse `loadContext(ctx, workDir)` when the command requires an initialized `.autogit.json` and valid Git repo; reuse `git.Open(ctx, workDir)` when config is optional (like `history` or `doctor`).
   - If the command creates OS-specific behavior (e.g., process spawning), put platform code in `internal/cli/*_windows.go` and `internal/cli/*_unix.go`.
2. Add tests in `internal/cli/cli_test.go`:
   - Use `setupRepo(t)` and `Execute(ctx, args, Options{WorkDir: repoDir, Stdin: ..., Stdout: &out, Stderr: &errBuf})`.
   - Set `t.Setenv("AUTOGIT_HOME", t.TempDir())` if the command touches the multi-repo registry.
   - Verify both happy path and invalid flag/argument error path.
3. Update the CLI Commands table and PowerShell examples in `README.md`.
4. Verify:
   ```powershell
   gofmt -l internal/cli
   go vet ./internal/cli/...
   go test -v ./internal/cli
   go build -o autogit.exe ./cmd/autogit
   .\autogit.exe help
   ```
   Confirm the new command appears cleanly in `help` output and all tests pass.
