---
name: add-config-option
description: >-
  Add a new .autogit.json configuration field with defaults, validation,
  `autogit config set` support, docs, and unit tests. Use when introducing
  or modifying any setting in AutoGit's JSON configuration schema.
---

# Add a Config Option

Update every place that owns `.autogit.json` schema, validation, CLI mutation, and documentation so defaults and error messages stay consistent.

## Steps

1. Edit `internal/config/config.go`:
   - Add the field to `Config` (or nested config struct) with a snake_case JSON tag (use `,omitempty` for optional fields so older `.autogit.json` files remain compatible).
   - Set its safe default in `Default()`.
   - Add bounds/format validation inside `Validate()` (append errors via `errs = append(errs, ...)` so `errors.Join` reports all issues together).
   - Add a `SettingDoc` entry (`Key`, `Description`, `Default`) in `SettingsDocs()`.
2. Edit `internal/config/set.go`:
   - Add a `case "<json_key>":` branch in `SetValue` using `parseBool`, `parseInt`, `parseList`, or trimmed string parsing.
   - Confirm `next.Validate()` still guards invalid updates before mutating `*cfg`.
3. Update `internal/config/presets.go` only if a preset (`go`, `node`, `python`, `strict`) should configure this option.
4. Wire the setting into the consuming package (e.g., `internal/runner/runner.go`, `internal/git/staging.go`, `internal/watcher/watcher.go`, or `internal/cli/cli.go`).
5. Add unit tests in `internal/config/config_test.go`:
   - Invalid value case(s) in `TestValidateErrors`.
   - `TestSetValueValidAndInvalid` coverage for the new key.
   - Round-trip or omitted-field inheritance test if behavior is non-trivial.
6. Update `.autogit.example.json` to match `config.Default()`, and document the setting in `README.md`.
7. Verify:
   ```powershell
   gofmt -l internal/config
   go vet ./internal/config/...
   go test -v ./internal/config
   ```
   Confirm `gofmt -l` outputs nothing and all tests pass.
