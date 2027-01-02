package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"autogit/internal/memory"
)

func TestCLIMemoryInstallStatusUninstall(t *testing.T) {
	t.Setenv("AUTOGIT_HOME", t.TempDir())
	profilePath := filepath.Join(t.TempDir(), "Microsoft.PowerShell_profile.ps1")
	ctx := context.Background()

	var out, errBuf bytes.Buffer
	code := Execute(ctx, []string{"memory", "install-shell", "--profile", profilePath, "--binary", `C:\bin\autogit.exe`}, Options{
		Stdout: &out,
		Stderr: &errBuf,
	})
	if code != 0 {
		t.Fatalf("install-shell failed (code=%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Installed PowerShell hook script") {
		t.Fatalf("unexpected install output: %s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	code = Execute(ctx, []string{"memory", "shell-status", "--profile", profilePath}, Options{
		Stdout: &out,
		Stderr: &errBuf,
	})
	if code != 0 {
		t.Fatalf("shell-status failed (code=%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Hook installed: true") {
		t.Fatalf("expected Hook installed: true, got:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	code = Execute(ctx, []string{"memory", "uninstall-shell", "--profile", profilePath}, Options{
		Stdout: &out,
		Stderr: &errBuf,
	})
	if code != 0 {
		t.Fatalf("uninstall-shell failed (code=%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Removed RepoMemory block") {
		t.Fatalf("unexpected uninstall output: %s", out.String())
	}
}

func TestCLIMemoryCaptureAndOptOuts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	repoDir, _ := setupRepo(t)
	nonGitDir := t.TempDir()
	ctx := context.Background()

	// 1. Multiline base64 command inside Git repo is captured.
	multiline := "go test ./...\ngo vet ./..."
	b64 := base64.StdEncoding.EncodeToString([]byte(multiline))
	var out, errBuf bytes.Buffer
	code := Execute(ctx, []string{
		"memory", "capture",
		"--cwd", repoDir,
		"--command-b64", b64,
		"--exit-code", "0",
		"--session-id", "sess-cli",
		"--shell", "pwsh",
		"--duration-ms", "125",
	}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf})
	if code != 0 {
		t.Fatalf("memory capture failed (code=%d): %s", code, errBuf.String())
	}

	// 2. Non-Git dir is silently ignored (exit 0).
	out.Reset()
	errBuf.Reset()
	code = Execute(ctx, []string{
		"memory", "capture",
		"--cwd", nonGitDir,
		"--command", "echo outside",
		"--session-id", "sess-cli",
		"--shell", "pwsh",
	}, Options{WorkDir: nonGitDir, Stdout: &out, Stderr: &errBuf})
	if code != 0 {
		t.Fatalf("expected non-git capture to exit 0, got %d: %s", code, errBuf.String())
	}

	// 3. Env var disable skips capture.
	t.Setenv("AUTOGIT_MEMORY_DISABLED", "1")
	code = Execute(ctx, []string{
		"memory", "capture",
		"--cwd", repoDir,
		"--command", "echo disabled-env",
		"--session-id", "sess-cli-2",
		"--shell", "pwsh",
	}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf})
	if code != 0 {
		t.Fatalf("expected disabled capture to exit 0, got %d: %s", code, errBuf.String())
	}
	t.Setenv("AUTOGIT_MEMORY_DISABLED", "")

	// 4. Explicit .autogit.json memory.enabled=false opts out.
	cfgPath := filepath.Join(repoDir, ".autogit.json")
	if err := os.WriteFile(cfgPath, []byte(`{"debounce_seconds":5,"memory":{"enabled":false}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code = Execute(ctx, []string{
		"memory", "capture",
		"--cwd", repoDir,
		"--command", "echo disabled-cfg",
		"--session-id", "sess-cli-3",
		"--shell", "pwsh",
	}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf})
	if code != 0 {
		t.Fatalf("expected config opt-out capture to exit 0, got %d: %s", code, errBuf.String())
	}

	// Verify only the first multiline command was stored.
	dbPath := filepath.Join(home, memory.DefaultDBFileName)
	store, err := memory.Open(dbPath)
	if err != nil {
		t.Fatalf("open memory db failed: %v", err)
	}
	defer store.Close()

	canonical, err := memory.NormalizeCanonicalPath(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.GetRepositoryByCanonicalPath(ctx, canonical)
	if err != nil {
		t.Fatalf("repo lookup failed: %v", err)
	}
	cmds, err := store.RecentCommands(ctx, repo.ID, memory.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("RecentCommands failed: %v", err)
	}
	if len(cmds) != 1 || cmds[0].Command != multiline || cmds[0].DurationMS != 125 {
		t.Fatalf("unexpected captured commands: %+v", cmds)
	}
}

func TestCLIMemoryQueryAndManagementCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	ctx := context.Background()

	repoA, _ := setupRepo(t)
	repoB, _ := setupRepo(t)
	nonGitDir := t.TempDir()

	dbPath := filepath.Join(home, memory.DefaultDBFileName)
	store, err := memory.Open(dbPath)
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	now := time.Now().UTC()
	var idMultiline int64
	var idRepoB int64
	multiline := "go test ./...\nif ($LASTEXITCODE -ne 0) { exit 1 }"
	for i, spec := range []struct {
		dir string
		cmd string
		ec  int
	}{
		{repoA, "docker compose up", 0},
		{repoA, "go test ./...", 0},
		{repoA, "go test ./...", 1},
		{repoA, multiline, 0},
		{repoB, "docker run alpine", 0},
	} {
		res, err := memory.Ingest(ctx, store, memory.IngestInput{
			Command:   spec.cmd,
			Cwd:       spec.dir,
			ExitCode:  spec.ec,
			SessionID: "sess-m3",
			Shell:     "pwsh",
			Timestamp: now.Add(time.Duration(i) * 5 * time.Second),
		})
		if err != nil {
			_ = store.Close()
			t.Fatalf("seed ingest %q failed: %v", spec.cmd, err)
		}
		if spec.cmd == multiline {
			idMultiline = res.Command.ID
		}
		if spec.dir == repoB {
			idRepoB = res.Command.ID
		}
	}
	_ = store.Close()

	run := func(workDir, input string, args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: workDir,
			Stdin:   strings.NewReader(input),
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	// 1. recent inside repoA shows only repoA commands.
	code, out, errStr := run(repoA, "", "memory", "recent", "-n", "10")
	if code != 0 {
		t.Fatalf("recent failed (code=%d): %s", code, errStr)
	}
	if !strings.Contains(out, "docker compose up") || strings.Contains(out, "alpine") {
		t.Fatalf("recent isolation failed:\n%s", out)
	}

	// 2. recent --success hides failed command.
	code, out, errStr = run(repoA, "", "memory", "recent", "--success")
	if code != 0 || strings.Contains(out, "\t1\t") {
		t.Fatalf("recent --success failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// 3. recent outside Git repo without --repo MUST fail (never return global history).
	code, out, _ = run(nonGitDir, "", "memory", "recent")
	if code == 0 || strings.Contains(out, "docker") {
		t.Fatalf("expected non-git recent to fail without leaking history, code=%d out=%s", code, out)
	}

	// 4. search with positional query BEFORE --repo flag.
	code, out, errStr = run(nonGitDir, "", "memory", "search", "docker", "--repo", repoB)
	if code != 0 {
		t.Fatalf("search --repo failed (code=%d): %s", code, errStr)
	}
	if !strings.Contains(out, "docker run alpine") || strings.Contains(out, "compose") {
		t.Fatalf("search isolation failed:\n%s", out)
	}

	// 5. top shows frequency count.
	code, out, errStr = run(repoA, "", "memory", "top", "-n", "5")
	if code != 0 || !strings.Contains(out, "go test ./...") {
		t.Fatalf("top failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// 6. stats shows totals.
	code, out, errStr = run(repoA, "", "memory", "stats")
	if code != 0 || !strings.Contains(out, "Total commands:  4") {
		t.Fatalf("stats failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// 7. repos lists both tracked repos.
	code, out, errStr = run(nonGitDir, "", "memory", "repos")
	if code != 0 || !strings.Contains(out, filepath.Base(repoA)) || !strings.Contains(out, filepath.Base(repoB)) {
		t.Fatalf("repos failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// 8. show displays full multiline command in own repo, fails for foreign command ID.
	code, out, errStr = run(repoA, "", "memory", "show", strconvFormat(idMultiline))
	if code != 0 || !strings.Contains(out, multiline) {
		t.Fatalf("show failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
	code, _, _ = run(repoA, "", "memory", "show", strconvFormat(idRepoB))
	if code == 0 {
		t.Fatal("expected show of foreign repo command ID to fail")
	}

	// 9. export --preview, json --out, and text format.
	code, out, errStr = run(repoA, "", "memory", "export", "--preview")
	if code != 0 || !strings.Contains(out, "Commands: 4") {
		t.Fatalf("export --preview failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
	exportPath := filepath.Join(t.TempDir(), "export.json")
	code, _, errStr = run(repoA, "", "memory", "export", "--format", "json", "--out", exportPath)
	if code != 0 {
		t.Fatalf("export json --out failed (code=%d): %s", code, errStr)
	}
	exportBytes, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	var exported struct {
		Commands []memory.Command `json:"commands"`
	}
	if err := json.Unmarshal(exportBytes, &exported); err != nil || len(exported.Commands) != 4 {
		t.Fatalf("invalid exported JSON (err=%v, len=%d)", err, len(exported.Commands))
	}
	code, out, errStr = run(repoA, "", "memory", "export", "--format", "text")
	if code != 0 || !strings.Contains(out, "docker compose up") {
		t.Fatalf("export text failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// 10. clear declined preserves history; clear --yes removes only repoA.
	code, out, errStr = run(repoA, "n\n", "memory", "clear")
	if code != 0 || !strings.Contains(out, "Cancelled") {
		t.Fatalf("clear cancel failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
	code, out, errStr = run(repoA, "", "memory", "clear", "--yes")
	if code != 0 || !strings.Contains(out, "Deleted 4 command(s)") {
		t.Fatalf("clear --yes failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
	code, out, errStr = run(repoB, "", "memory", "recent")
	if code != 0 || !strings.Contains(out, "docker run alpine") {
		t.Fatalf("clearing repoA must not affect repoB (code=%d, err=%s):\n%s", code, errStr, out)
	}
}

func strconvFormat(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func TestCLIMemoryWorkflows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	ctx := context.Background()

	repoDir, _ := setupRepo(t)
	dbPath := filepath.Join(home, memory.DefaultDBFileName)
	store, err := memory.Open(dbPath)
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	now := time.Now().UTC()
	c1, err := memory.Ingest(ctx, store, memory.IngestInput{Command: "go test ./...", Cwd: repoDir, SessionID: "s1", Timestamp: now})
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	c2, err := memory.Ingest(ctx, store, memory.IngestInput{Command: "go build ./cmd/autogit", Cwd: repoDir, SessionID: "s1", Timestamp: now.Add(15 * time.Second)})
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if _, err := memory.Ingest(ctx, store, memory.IngestInput{Command: "go test ./...", Cwd: repoDir, SessionID: "s2", Timestamp: now.Add(20 * time.Minute)}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if _, err := memory.Ingest(ctx, store, memory.IngestInput{Command: "go build ./cmd/autogit", Cwd: repoDir, SessionID: "s2", Timestamp: now.Add(20*time.Minute + 15*time.Second)}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	_ = store.Close()

	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: repoDir,
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	code, out, errStr := run("memory", "workflows", "discover")
	if code != 0 || !strings.Contains(out, "RELEASE") || !strings.Contains(out, "go test ./...") {
		t.Fatalf("workflows discover failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	ids := strconvFormat(c1.Command.ID) + "," + strconvFormat(c2.Command.ID)
	code, out, errStr = run("memory", "workflows", "create", "ship", "--ids", ids, "--desc", "verify and build")
	if code != 0 || !strings.Contains(out, `Created workflow "ship"`) {
		t.Fatalf("workflows create failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	code, out, errStr = run("memory", "workflows", "list")
	if code != 0 || !strings.Contains(out, "ship") {
		t.Fatalf("workflows list failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	code, out, errStr = run("memory", "workflows", "show", "ship")
	if code != 0 || !strings.Contains(out, "go build ./cmd/autogit") {
		t.Fatalf("workflows show failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	code, out, errStr = run("memory", "workflows", "export", "ship", "--format", "shell")
	if code != 0 || !strings.Contains(out, "go test ./...") {
		t.Fatalf("workflows export failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	code, out, errStr = run("memory", "workflows", "rename", "ship", "release")
	if code != 0 || !strings.Contains(out, `Renamed workflow "ship" to "release"`) {
		t.Fatalf("workflows rename failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	code, out, errStr = run("memory", "workflows", "delete", "release")
	if code != 0 || !strings.Contains(out, `Deleted workflow "release"`) {
		t.Fatalf("workflows delete failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
}

func TestCLIMemorySecurityPausePruneCheck(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	ctx := context.Background()
	repoDir, _ := setupRepo(t)

	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: repoDir,
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	// Pause -> capture silently skipped -> resume.
	code, out, errStr := run("memory", "pause", "--for", "10m", "--reason", "entering secrets")
	if code != 0 || !strings.Contains(out, "paused") {
		t.Fatalf("memory pause failed (code=%d, err=%s): %s", code, errStr, out)
	}
	code, out, errStr = run("memory", "shell-status")
	if code != 0 || !strings.Contains(out, "Capture paused: true") {
		t.Fatalf("expected Capture paused: true in shell-status, got (code=%d, err=%s):\n%s", code, errStr, out)
	}
	code, _, errStr = run("memory", "capture", "--cwd", repoDir, "--command", "echo should-skip", "--session-id", "sp")
	if code != 0 {
		t.Fatalf("paused capture failed (code=%d): %s", code, errStr)
	}
	code, out, errStr = run("memory", "resume")
	if code != 0 || !strings.Contains(out, "resumed") {
		t.Fatalf("memory resume failed (code=%d, err=%s): %s", code, errStr, out)
	}

	// Capture with secret must redact before writing to SQLite.
	code, _, errStr = run("memory", "capture", "--cwd", repoDir, "--command", "OPENAI_API_KEY=sk-1234567890abcdef1234 go test", "--session-id", "sr")
	if code != 0 {
		t.Fatalf("secret capture failed (code=%d): %s", code, errStr)
	}

	code, out, errStr = run("memory", "recent")
	if code != 0 || strings.Contains(out, "should-skip") || strings.Contains(out, "sk-1234567890abcdef1234") || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("unexpected recent after pause/resume/redact (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// Seed an old command directly and test `memory prune --days 30`.
	dbPath := filepath.Join(home, memory.DefaultDBFileName)
	store, err := memory.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := memory.Ingest(ctx, store, memory.IngestInput{
		Command:   "echo expired",
		Cwd:       repoDir,
		Timestamp: time.Now().UTC().AddDate(0, 0, -40),
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	_ = store.Close()

	code, out, errStr = run("memory", "prune", "--days", "30")
	if code != 0 || !strings.Contains(out, "Pruned 1 command(s)") {
		t.Fatalf("memory prune failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	code, out, errStr = run("memory", "check", "--rebuild-fts")
	if code != 0 || !strings.Contains(out, "Integrity check: ok (ok=true)") {
		t.Fatalf("memory check failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// Ranked and natural-language search flags.
	code, out, errStr = run("memory", "search", "how do i run tests", "--nl")
	if code != 0 || !strings.Contains(out, "go test") {
		t.Fatalf("memory search --nl failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
	code, out, errStr = run("memory", "search", "go test", "--rank")
	if code != 0 || !strings.Contains(out, "go test") {
		t.Fatalf("memory search --rank failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
}

func TestCLIMemoryRelocateAndImport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	ctx := context.Background()

	srcRepo, _ := setupRepo(t)
	dstRepo, _ := setupRepo(t)

	// Configure a shared remote URL so relocation candidate discovery works.
	remoteURL := "https://github.com/example/reloc-repo.git"
	runGit(t, srcRepo, "remote", "set-url", "origin", remoteURL)
	runGit(t, dstRepo, "remote", "set-url", "origin", remoteURL)

	run := func(workDir string, args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: workDir,
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	// Capture two commands in srcRepo (one with a secret that must be redacted).
	if code, _, errStr := run(srcRepo, "memory", "capture", "--cwd", srcRepo, "--command", "go test ./...", "--session-id", "s1"); code != 0 {
		t.Fatalf("capture 1 failed: %s", errStr)
	}
	if code, _, errStr := run(srcRepo, "memory", "capture", "--cwd", srcRepo, "--command", "API_KEY=sk-1234567890abcdef1234 go vet ./...", "--session-id", "s1"); code != 0 {
		t.Fatalf("capture 2 failed: %s", errStr)
	}

	// Export from srcRepo and import into dstRepo.
	exportPath := filepath.Join(t.TempDir(), "export.json")
	if code, _, errStr := run(srcRepo, "memory", "export", "--format", "json", "--out", exportPath); code != 0 {
		t.Fatalf("export failed: %s", errStr)
	}
	code, out, errStr := run(dstRepo, "memory", "import", exportPath)
	if code != 0 || !strings.Contains(out, "Imported 2 command(s)") {
		t.Fatalf("import failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
	// Re-importing the same file skips duplicates cleanly.
	code, out, errStr = run(dstRepo, "memory", "import", exportPath)
	if code != 0 || !strings.Contains(out, "duplicates skipped: 2") {
		t.Fatalf("re-import dedup failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// List relocation candidates for the remote URL.
	code, out, errStr = run(srcRepo, "memory", "relocate", "--candidates")
	if code != 0 || !strings.Contains(out, filepath.Base(srcRepo)) {
		t.Fatalf("relocate --candidates failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	// Look up srcRepo ID and relocate it to a moved directory.
	dbPath := filepath.Join(home, memory.DefaultDBFileName)
	store, err := memory.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := memory.NormalizeCanonicalPath(srcRepo)
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	repoRec, err := store.GetRepositoryByCanonicalPath(ctx, canonical)
	_ = store.Close()
	if err != nil {
		t.Fatal(err)
	}

	movedPath := filepath.Join(t.TempDir(), "moved-repo")
	if err := os.Rename(srcRepo, movedPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { makeTreeWritable(movedPath) })

	code, out, errStr = run(movedPath, "memory", "relocate", "--id", strconvFormat(repoRec.ID), "--to", movedPath)
	if code != 0 || !strings.Contains(out, "2 command(s) preserved") {
		t.Fatalf("relocate --id failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
}

func TestCLIMemoryPinsSessionsAndJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	ctx := context.Background()
	repoDir, _ := setupRepo(t)

	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: repoDir,
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	if code, _, errStr := run("memory", "capture", "--cwd", repoDir, "--command", "go test ./...", "--session-id", "sess-a", "--shell", "pwsh"); code != 0 {
		t.Fatalf("capture failed: %s", errStr)
	}

	code, out, errStr := run("memory", "recent", "--session", "sess-a", "--json")
	if code != 0 {
		t.Fatalf("recent --json failed: %s", errStr)
	}
	var cmds []memory.Command
	if err := json.Unmarshal([]byte(out), &cmds); err != nil || len(cmds) != 1 {
		t.Fatalf("invalid recent --json: %s (err=%v)", out, err)
	}
	idStr := strconvFormat(cmds[0].ID)

	code, out, errStr = run("memory", "pin", idStr, "--label", "test", "--note", "unit suite")
	if code != 0 || !strings.Contains(out, "Pinned command") {
		t.Fatalf("pin failed (code=%d, err=%s): %s", code, errStr, out)
	}

	code, out, errStr = run("memory", "pins", "--json")
	if code != 0 {
		t.Fatalf("pins --json failed: %s", errStr)
	}
	var pins []memory.PinnedCommand
	if err := json.Unmarshal([]byte(out), &pins); err != nil || len(pins) != 1 || pins[0].Label != "test" {
		t.Fatalf("invalid pins --json: %s (err=%v)", out, err)
	}

	code, out, errStr = run("memory", "sessions", "--json")
	if code != 0 {
		t.Fatalf("sessions --json failed: %s", errStr)
	}
	var sessions []memory.SessionSummary
	if err := json.Unmarshal([]byte(out), &sessions); err != nil || len(sessions) != 1 || sessions[0].SessionID != "sess-a" {
		t.Fatalf("invalid sessions --json: %s (err=%v)", out, err)
	}

	code, out, errStr = run("memory", "unpin", idStr)
	if code != 0 || !strings.Contains(out, "Unpinned command") {
		t.Fatalf("unpin failed (code=%d, err=%s): %s", code, errStr, out)
	}

	code, out, errStr = run("memory", "insights", "--json")
	if code != 0 {
		t.Fatalf("insights --json failed: %s", errStr)
	}
	var ins memory.RepoInsights
	if err := json.Unmarshal([]byte(out), &ins); err != nil || ins.Repository.DisplayName == "" {
		t.Fatalf("invalid insights --json: %s (err=%v)", out, err)
	}

	code, out, errStr = run("memory", "compact", "--json")
	if code != 0 {
		t.Fatalf("compact --json failed: %s", errStr)
	}
	var comp memory.CompactResult
	if err := json.Unmarshal([]byte(out), &comp); err != nil || comp.AfterBytes <= 0 {
		t.Fatalf("invalid compact --json: %s (err=%v)", out, err)
	}

	// Corrupt the DB and verify `memory check --repair` backs it up and re-initializes cleanly.
	dbPath := filepath.Join(home, memory.DefaultDBFileName)
	if err := os.WriteFile(dbPath, []byte("corrupt bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errStr = run("memory", "check", "--repair")
	if code != 0 || !strings.Contains(out, "Backed up corrupt DB to:") || !strings.Contains(out, "Integrity check: ok (ok=true)") {
		t.Fatalf("check --repair failed (code=%d, err=%s):\n%s", code, errStr, out)
	}
}

func TestCLIMemoryGlobalSearchOverviewAndPrivacyTest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	ctx := context.Background()

	repoA, _ := setupRepo(t)
	repoB, _ := setupRepo(t)

	run := func(workDir string, args ...string) (int, string, string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{WorkDir: workDir, Stdout: &out, Stderr: &errBuf})
		return code, out.String(), errBuf.String()
	}

	if code, _, errStr := run(repoA, "memory", "capture", "--cwd", repoA, "--command", "docker compose up", "--session-id", "s1"); code != 0 {
		t.Fatalf("capture A failed: %s", errStr)
	}
	if code, _, errStr := run(repoB, "memory", "capture", "--cwd", repoB, "--command", "docker build .", "--session-id", "s2"); code != 0 {
		t.Fatalf("capture B failed: %s", errStr)
	}

	// --all-repos finds matches across both repos.
	code, out, errStr := run(repoA, "memory", "search", "docker", "--all-repos", "--json")
	if code != 0 {
		t.Fatalf("search --all-repos failed: %s", errStr)
	}
	var matches []memory.GlobalCommandMatch
	if err := json.Unmarshal([]byte(out), &matches); err != nil || len(matches) != 2 {
		t.Fatalf("invalid search --all-repos output: %s (%v)", out, err)
	}

	// overview --json
	code, out, errStr = run(repoA, "memory", "overview", "--json")
	if code != 0 {
		t.Fatalf("overview --json failed: %s", errStr)
	}
	var ov memory.GlobalOverview
	if err := json.Unmarshal([]byte(out), &ov); err != nil || ov.TotalRepos != 2 || ov.TotalCommands != 2 {
		t.Fatalf("invalid overview --json: %s (%v)", out, err)
	}

	// privacy-test --json
	code, out, errStr = run(repoA, "memory", "privacy-test", "TOKEN=secret123456 go test", "--json")
	if code != 0 {
		t.Fatalf("privacy-test failed: %s", errStr)
	}
	var san memory.SanitizeResult
	if err := json.Unmarshal([]byte(out), &san); err != nil || !san.Redacted || strings.Contains(san.Command, "secret123456") {
		t.Fatalf("invalid privacy-test output: %s (%v)", out, err)
	}

	// --since filter
	code, out, errStr = run(repoA, "memory", "recent", "--since", "24h", "--json")
	if code != 0 || !strings.Contains(out, "docker compose up") {
		t.Fatalf("recent --since 24h failed (code=%d, err=%s): %s", code, errStr, out)
	}

	// gc --dry-run and gc --yes after deleting repoB on disk
	makeTreeWritable(repoB)
	if err := os.RemoveAll(repoB); err != nil {
		t.Fatal(err)
	}
	code, out, errStr = run(repoA, "memory", "gc", "--dry-run")
	if code != 0 || !strings.Contains(out, filepath.Base(repoB)) {
		t.Fatalf("gc --dry-run failed (code=%d, err=%s): %s", code, errStr, out)
	}
	code, out, errStr = run(repoA, "memory", "gc", "--yes")
	if code != 0 || !strings.Contains(out, "Removed 1 orphan") {
		t.Fatalf("gc --yes failed (code=%d, err=%s): %s", code, errStr, out)
	}

	code, out, errStr = run(repoA, "memory", "shell-status", "--all")
	if code != 0 || !strings.Contains(out, "powershell") || !strings.Contains(out, "bash") || !strings.Contains(out, "zsh") {
		t.Fatalf("shell-status --all failed (code=%d, err=%s):\n%s", code, errStr, out)
	}

	code, out, errStr = run(repoA, "memory", "trends", "--days", "7", "--json")
	if code != 0 {
		t.Fatalf("trends --json failed (code=%d, err=%s): %s", code, errStr, out)
	}
	var trends []memory.DailyTrend
	if err := json.Unmarshal([]byte(out), &trends); err != nil || len(trends) == 0 {
		t.Fatalf("invalid trends --json: %s (%v)", out, err)
	}

	// memory failed --json
	if code, _, errStr := run(repoA, "memory", "capture", "--cwd", repoA, "--command", "go build ./broken", "--exit-code", "2", "--session-id", "sf"); code != 0 {
		t.Fatalf("capture failed cmd failed: %s", errStr)
	}
	code, out, errStr = run(repoA, "memory", "failed", "--json")
	if code != 0 || !strings.Contains(out, "go build ./broken") {
		t.Fatalf("memory failed --json failed (code=%d, err=%s): %s", code, errStr, out)
	}

	code, out, errStr = run(repoA, "memory", "top", "--since", "7d", "--json")
	if code != 0 || !strings.Contains(out, "docker compose up") {
		t.Fatalf("memory top --since 7d failed (code=%d, err=%s): %s", code, errStr, out)
	}

	code, out, errStr = run(repoA, "memory", "branches", "--json")
	if code != 0 || !strings.Contains(out, `"main"`) {
		t.Fatalf("memory branches --json failed (code=%d, err=%s): %s", code, errStr, out)
	}

	// memory pick (select item 1)
	var pickOut, pickErr bytes.Buffer
	pickCode := Execute(ctx, []string{"memory", "pick", "-n", "5"}, Options{
		WorkDir: repoA,
		Stdin:   strings.NewReader("1\n"),
		Stdout:  &pickOut,
		Stderr:  &pickErr,
	})
	if pickCode != 0 || !strings.Contains(pickOut.String(), "Select [1-") {
		t.Fatalf("memory pick failed (code=%d, err=%s): %s", pickCode, pickErr.String(), pickOut.String())
	}
}
