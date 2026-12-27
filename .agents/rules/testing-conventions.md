---
trigger: glob
globs:
  - "**/*_test.go"
---

# Testing Conventions

- Always create isolated temporary repositories with `t.TempDir()` — never run tests against the real `autogit-cli` repository.
- On Windows, Git marks `.git/objects/*` files read-only; register `t.Cleanup(func() { makeTreeWritable(base) })` in every helper that creates a Git repo inside `t.TempDir()` so Go's temp cleanup succeeds cleanly.
- In local bare-repo test helpers, configure `remote.origin.receivepack=git-receive-pack` and (for fetch/pull/clone) `remote.origin.uploadpack=git-upload-pack` + `clone -b main` so tests avoid MSYS2 `sh.exe` failures inside Windows sandboxes without altering production `git push` commands.
- Use `t.Setenv("AUTOGIT_HOME", t.TempDir())` in any test that reads or writes the multi-repo registry (`internal/registry`, `internal/cli`).
- Use `httptest.NewServer` for webhook (`internal/notify`) and AI generator (`internal/message`) tests — never make live network calls in tests.
- Keep watcher timing tests short and deterministic (80–300 ms debounce/max-wait with generous 2–3 s receive timeouts).
- Use `Runner` test override fields (`PushBaseDelay`, `StopPollEvery`, `DebounceDur`, `MaxWaitDur`, `MaxFileSizeBytes`) instead of sleeping for seconds or creating 50 MB files.
