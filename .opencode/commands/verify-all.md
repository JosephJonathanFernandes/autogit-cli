---
description: Run gofmt, go vet, go test, and build autogit.exe, then summarize results.
---

Run the repository verification sequence (do not modify source files unless asked):

1. Check formatting: `gofmt -l .`
2. Run static analysis: `go vet ./...`
3. Run all tests: `go test -v ./...`
4. Build the Windows executable: `go build -o autogit.exe ./cmd/autogit`
5. Smoke-test `.\autogit.exe version` and `.\autogit.exe doctor`

Summarize pass/fail status per package, any failing test output, and whether `autogit.exe` built cleanly.
