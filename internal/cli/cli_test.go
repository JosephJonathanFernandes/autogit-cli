package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func makeTreeWritable(dir string) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			_ = os.Chmod(p, 0o644)
		}
		return nil
	})
}

func setupRepo(t *testing.T) (repoDir, bareRemote string) {
	t.Helper()
	base := t.TempDir()
	t.Cleanup(func() { makeTreeWritable(base) })
	bareRemote = filepath.Join(base, "remote.git")
	repoDir = filepath.Join(base, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, base, "init", "--bare", bareRemote)
	runGit(t, repoDir, "init", "-b", "main")
	runGit(t, repoDir, "config", "user.name", "CLI Test")
	runGit(t, repoDir, "config", "user.email", "cli@example.com")
	runGit(t, repoDir, "remote", "add", "origin", bareRemote)
	runGit(t, repoDir, "config", "remote.origin.receivepack", "git-receive-pack")
	return repoDir, bareRemote
}

func TestCLIVersionAndUnknownCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := Execute(context.Background(), []string{"version"}, Options{Stdout: &out, Stderr: &errBuf})
	if code != 0 || !strings.Contains(out.String(), Version) {
		t.Fatalf("version command failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"bogus"}, Options{Stdout: &out, Stderr: &errBuf})
	if code != 2 || !strings.Contains(errBuf.String(), "unknown command") {
		t.Fatalf("expected exit 2 for unknown command, got code=%d err=%q", code, errBuf.String())
	}
}

func TestCLIInitConfigStatusRunLogsStop(t *testing.T) {
	repoDir, bareRemote := setupRepo(t)
	ctx := context.Background()

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: repoDir,
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	// init creates .autogit.json
	code, out, errOut := run("init")
	if code != 0 {
		t.Fatalf("init failed: %d %s %s", code, out, errOut)
	}

	// second init without --force refuses to overwrite
	code, _, errOut = run("init")
	if code == 0 || !strings.Contains(errOut, "already exists") {
		t.Fatalf("expected init overwrite guard, got code=%d err=%q", code, errOut)
	}

	// config displays settings reference
	code, out, errOut = run("config")
	if code != 0 || !strings.Contains(out, "debounce_seconds") || !strings.Contains(out, "Settings Reference") {
		t.Fatalf("config failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// status reports branch, remote, runner state
	code, out, errOut = run("status")
	if code != 0 || !strings.Contains(out, "main") || !strings.Contains(out, "origin") || !strings.Contains(out, "stopped") {
		t.Fatalf("status failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// create a file and run manually
	if err := os.WriteFile(filepath.Join(repoDir, "feature.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run("run")
	if code != 0 {
		t.Fatalf("run failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if got := runGit(t, bareRemote, "log", "-1", "--pretty=%s", "main"); got != "feat: add .autogit.json and feature.go" {
		t.Fatalf("unexpected remote commit: %q", got)
	}

	// logs show recent activity
	code, out, errOut = run("logs", "-n", "10")
	if code != 0 || !strings.Contains(out, "committed") || !strings.Contains(out, "pushed") {
		t.Fatalf("logs failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// stop when not running succeeds cleanly
	code, out, errOut = run("stop")
	if code != 0 || !strings.Contains(out, "not currently running") {
		t.Fatalf("stop failed: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLIDryRunDaemonGuardAndReposDashboard(t *testing.T) {
	t.Setenv("AUTOGIT_HOME", t.TempDir())
	repoDir, _ := setupRepo(t)
	ctx := context.Background()

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: repoDir,
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	if code, _, errOut := run("init"); code != 0 {
		t.Fatalf("init failed: %d %s", code, errOut)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "draft.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// --dry-run previews without modifying index or HEAD
	code, out, errOut := run("run", "--dry-run")
	if code != 0 {
		t.Fatalf("dry-run failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "Dry run preview") || !strings.Contains(out, "draft.go") {
		t.Fatalf("unexpected dry-run output: %q", out)
	}

	// --daemon cannot be combined with --confirm
	code, _, errOut = run("start", "--daemon", "--confirm")
	if code == 0 || !strings.Contains(errOut, "cannot be combined") {
		t.Fatalf("expected daemon+confirm rejection, got code=%d err=%q", code, errOut)
	}

	// repos add, list, dashboard, remove
	code, out, errOut = run("repos", "add")
	if code != 0 || !strings.Contains(out, "Registered repository") {
		t.Fatalf("repos add failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = run("repos", "list")
	if code != 0 || !strings.Contains(strings.ToLower(out), strings.ToLower(repoDir)) {
		t.Fatalf("repos list failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = run("dashboard")
	if code != 0 || !strings.Contains(out, "Dashboard") || !strings.Contains(out, "main") {
		t.Fatalf("dashboard failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = run("repos", "remove")
	if code != 0 || !strings.Contains(out, "Removed repository") {
		t.Fatalf("repos remove failed: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLIConfigSetIgnoreStatsAndDoctor(t *testing.T) {
	repoDir, _ := setupRepo(t)
	ctx := context.Background()

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: repoDir,
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	if code, _, errOut := run("init"); code != 0 {
		t.Fatalf("init failed: %d %s", code, errOut)
	}

	code, out, errOut := run("config", "set", "debounce_seconds", "12")
	if code != 0 || !strings.Contains(out, "debounce_seconds = 12") {
		t.Fatalf("config set failed: code=%d out=%q err=%q", code, out, errOut)
	}

	code, _, errOut = run("config", "set", "debounce_seconds", "0")
	if code == 0 {
		t.Fatalf("expected config set validation failure, got code=0 err=%q", errOut)
	}

	code, out, errOut = run("ignore", "scratch/", "*.tmp")
	if code != 0 || !strings.Contains(out, ".autogitignore") {
		t.Fatalf("ignore failed: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = run("stats")
	if code != 0 || !strings.Contains(out, "Commits created:") {
		t.Fatalf("stats failed: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = run("doctor")
	if code != 0 || !strings.Contains(out, "[PASS] Git installed") || !strings.Contains(out, "Summary:") {
		t.Fatalf("doctor failed: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLIV04PresetInteractivePauseUndoSyncHistory(t *testing.T) {
	repoDir, _ := setupRepo(t)
	runGit(t, repoDir, "config", "remote.origin.uploadpack", "git-upload-pack")
	ctx := context.Background()

	runWithIn := func(in string, args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := Execute(ctx, args, Options{
			WorkDir: repoDir,
			Stdin:   strings.NewReader(in),
			Stdout:  &out,
			Stderr:  &errBuf,
		})
		return code, out.String(), errBuf.String()
	}

	// init --preset go
	code, out, errOut := runWithIn("", "init", "--preset", "go")
	if code != 0 || !strings.Contains(out, "Applied preset:  go") {
		t.Fatalf("init --preset go failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// init --force --interactive
	code, out, errOut = runWithIn("origin\n\n3\nfalse\nfalse\n", "init", "--force", "--interactive")
	if code != 0 || !strings.Contains(out, "Initialized AutoGit configuration") {
		t.Fatalf("init --interactive failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// pause & resume
	code, out, errOut = runWithIn("", "pause", "--for", "10m", "--reason", "debug")
	if code != 0 || !strings.Contains(out, "paused") {
		t.Fatalf("pause failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runWithIn("", "status")
	if code != 0 || !strings.Contains(out, "PAUSED") {
		t.Fatalf("expected PAUSED in status: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runWithIn("", "resume")
	if code != 0 || !strings.Contains(out, "resumed") {
		t.Fatalf("resume failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// run (local commit only since auto_push=false), history, undo
	if err := os.WriteFile(filepath.Join(repoDir, "demo.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runWithIn("", "run"); code != 0 {
		t.Fatalf("run failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runWithIn("", "history", "-n", "5")
	if code != 0 || !strings.Contains(out, "[local]") || !strings.Contains(out, "demo.go") {
		t.Fatalf("history failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runWithIn("", "undo")
	if code != 0 || !strings.Contains(out, "Undid commit") {
		t.Fatalf("undo failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// sync against empty bare remote succeeds
	code, out, errOut = runWithIn("", "sync")
	if code != 0 || !strings.Contains(out, "Fetching origin") {
		t.Fatalf("sync failed: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLICompletion(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		shell string
		want  string
	}{
		{"powershell", "Register-ArgumentCompleter"},
		{"bash", "_autogit_completions"},
		{"zsh", "#compdef autogit"},
	} {
		var out, errBuf bytes.Buffer
		code := Execute(ctx, []string{"completion", tc.shell}, Options{Stdout: &out, Stderr: &errBuf})
		if code != 0 || !strings.Contains(out.String(), tc.want) || !strings.Contains(out.String(), "relocate") {
			t.Fatalf("completion %s failed: code=%d err=%q out=%q", tc.shell, code, errBuf.String(), out.String())
		}
	}

	var out, errBuf bytes.Buffer
	if code := Execute(ctx, []string{"completion", "fish"}, Options{Stdout: &out, Stderr: &errBuf}); code == 0 {
		t.Fatal("expected unsupported shell error for fish")
	}
}

func TestCLIStatusAndDoctorJSON(t *testing.T) {
	t.Setenv("AUTOGIT_HOME", t.TempDir())
	repoDir, _ := setupRepo(t)
	ctx := context.Background()

	var out, errBuf bytes.Buffer
	code := Execute(ctx, []string{"status", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf})
	if code != 0 {
		t.Fatalf("status --json failed: code=%d err=%q", code, errBuf.String())
	}
	var statusDoc struct {
		Version string `json:"version"`
		Branch  string `json:"branch"`
	}
	if err := json.Unmarshal(out.Bytes(), &statusDoc); err != nil || statusDoc.Version != Version || statusDoc.Branch != "main" {
		t.Fatalf("invalid status --json output: %s (err=%v)", out.String(), err)
	}

	out.Reset()
	errBuf.Reset()
	code = Execute(ctx, []string{"doctor", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf})
	if code != 0 {
		t.Fatalf("doctor --json failed: code=%d err=%q", code, errBuf.String())
	}
	var docDoc struct {
		Version  string `json:"version"`
		Failures int    `json:"failures"`
		Checks   []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(out.Bytes(), &docDoc); err != nil || docDoc.Version != Version || docDoc.Failures != 0 || len(docDoc.Checks) == 0 {
		t.Fatalf("invalid doctor --json output: %s (err=%v)", out.String(), err)
	}

	// history --json, stats --json, config --json, dashboard --json
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"history", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("history --json failed: code=%d err=%q", code, errBuf.String())
	}
	var histEntries []any
	if err := json.Unmarshal(out.Bytes(), &histEntries); err != nil {
		t.Fatalf("invalid history --json: %s (%v)", out.String(), err)
	}

	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"stats", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("stats --json failed: code=%d err=%q", code, errBuf.String())
	}
	var statsDoc map[string]any
	if err := json.Unmarshal(out.Bytes(), &statsDoc); err != nil {
		t.Fatalf("invalid stats --json: %s (%v)", out.String(), err)
	}

	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"config", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("config --json failed: code=%d err=%q", code, errBuf.String())
	}
	var cfgDoc map[string]any
	if err := json.Unmarshal(out.Bytes(), &cfgDoc); err != nil {
		t.Fatalf("invalid config --json: %s (%v)", out.String(), err)
	}

	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"dashboard", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("dashboard --json failed: code=%d err=%q", code, errBuf.String())
	}
	var dashDoc []any
	if err := json.Unmarshal(out.Bytes(), &dashDoc); err != nil {
		t.Fatalf("invalid dashboard --json: %s (%v)", out.String(), err)
	}

	// status --files --json includes file breakdown
	if err := os.WriteFile(filepath.Join(repoDir, "untracked.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"status", "--files", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("status --files --json failed: code=%d err=%q", code, errBuf.String())
	}
	var stFiles struct {
		Files struct {
			Untracked []string `json:"untracked"`
		} `json:"files"`
	}
	if err := json.Unmarshal(out.Bytes(), &stFiles); err != nil || len(stFiles.Files.Untracked) != 1 || stFiles.Files.Untracked[0] != "untracked.txt" {
		t.Fatalf("invalid status --files --json: %s (%v)", out.String(), err)
	}

	// version --json
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"version", "--json"}, Options{Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("version --json failed: code=%d err=%q", code, errBuf.String())
	}
	var verDoc map[string]string
	if err := json.Unmarshal(out.Bytes(), &verDoc); err != nil || verDoc["version"] != Version {
		t.Fatalf("invalid version --json: %s (%v)", out.String(), err)
	}

	// diff (unstaged) and diff --staged
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"diff"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("diff failed: code=%d err=%q", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"diff", "--staged"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("diff --staged failed: code=%d err=%q", code, errBuf.String())
	}

	// logs --json
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"logs", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("logs --json failed: code=%d err=%q", code, errBuf.String())
	}
	var logLines []string
	if err := json.Unmarshal(out.Bytes(), &logLines); err != nil {
		t.Fatalf("invalid logs --json: %s (%v)", out.String(), err)
	}

	// config validate (fails before init, succeeds after init)
	if code := Execute(ctx, []string{"config", "validate"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code == 0 {
		t.Fatal("expected config validate to fail when .autogit.json is missing")
	}
	if code := Execute(ctx, []string{"init"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("init failed: %s", errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"config", "validate", "--json"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("config validate --json failed: %s", errBuf.String())
	}
	var valDoc map[string]any
	if err := json.Unmarshal(out.Bytes(), &valDoc); err != nil || valDoc["valid"] != true {
		t.Fatalf("invalid config validate --json: %s (%v)", out.String(), err)
	}

	// ignore --list & logs --since
	if code := Execute(ctx, []string{"ignore", "*.log"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("ignore *.log failed: %s", errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"ignore", "--list"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 || !strings.Contains(out.String(), "*.log") {
		t.Fatalf("ignore --list failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Execute(ctx, []string{"logs", "--since", "24h"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("logs --since 24h failed: code=%d err=%q", code, errBuf.String())
	}

	// config reset --yes
	if code := Execute(ctx, []string{"config", "reset", "--yes"}, Options{WorkDir: repoDir, Stdout: &out, Stderr: &errBuf}); code != 0 {
		t.Fatalf("config reset --yes failed: code=%d err=%q", code, errBuf.String())
	}
}
