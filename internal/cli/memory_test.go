package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
