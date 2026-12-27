package runner

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"autogit/internal/config"
	"autogit/internal/git"
	"autogit/internal/logger"
)

func testGit(t *testing.T, dir string, args ...string) string {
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

func setupTempRepo(t *testing.T) (repoDir, bareRemote string, repo *git.Repository, gitDir string) {
	t.Helper()
	base := t.TempDir()
	t.Cleanup(func() { makeTreeWritable(base) })
	bareRemote = filepath.Join(base, "remote.git")
	repoDir = filepath.Join(base, "work")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	testGit(t, base, "init", "--bare", bareRemote)
	testGit(t, repoDir, "init", "-b", "main")
	testGit(t, repoDir, "config", "user.name", "Runner Test")
	testGit(t, repoDir, "config", "user.email", "runner@example.com")
	testGit(t, repoDir, "remote", "add", "origin", bareRemote)
	testGit(t, repoDir, "config", "remote.origin.receivepack", "git-receive-pack")

	var err error
	repo, err = git.Open(context.Background(), repoDir)
	if err != nil {
		t.Fatal(err)
	}
	gitDir, err = repo.GitDir(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return repoDir, bareRemote, repo, gitDir
}

func TestRunOnceCommitsAndPushes(t *testing.T) {
	repoDir, bareRemote, repo, gitDir := setupTempRepo(t)
	cfg := config.Default()
	r := New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))
	r.PushBaseDelay = time.Millisecond

	if err := os.WriteFile(filepath.Join(repoDir, "hello.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := r.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}
	if res.CommitHash == "" || !res.Pushed {
		t.Fatalf("expected commit and push, got %+v", res)
	}

	remoteLog := testGit(t, bareRemote, "log", "-1", "--pretty=%s", "main")
	if remoteLog != "feat: add hello.go" {
		t.Fatalf("unexpected remote commit message: %q", remoteLog)
	}
}

func TestRunOnceConfirmationAcceptAndDecline(t *testing.T) {
	repoDir, _, repo, gitDir := setupTempRepo(t)
	cfg := config.Default()
	cfg.RequireConfirmation = true
	cfg.AutoPush = false

	target := filepath.Join(repoDir, "notes.md")
	if err := os.WriteFile(target, []byte("# notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Decline first.
	var out bytes.Buffer
	r := New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))
	r.Input = strings.NewReader("n\n")
	r.Output = &out

	res, err := r.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce decline failed: %v", err)
	}
	if !res.Declined || res.CommitHash != "" {
		t.Fatalf("expected declined with no commit, got %+v", res)
	}
	st, err := repo.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.HasStaged() {
		t.Fatalf("declined files must be unstaged, got %+v", st.Staged)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("working tree file must remain after decline: %v", err)
	}

	// Now accept.
	r.Input = strings.NewReader("y\n")
	res, err = r.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce accept failed: %v", err)
	}
	if res.Declined || res.CommitHash == "" {
		t.Fatalf("expected accepted commit, got %+v", res)
	}
}

func TestRunOncePausesOnUserStagedChanges(t *testing.T) {
	repoDir, _, repo, gitDir := setupTempRepo(t)
	if err := os.WriteFile(filepath.Join(repoDir, "staged.txt"), []byte("user\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, repoDir, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(repoDir, "unstaged.txt"), []byte("auto\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	r := New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))

	res, err := r.RunOnce(context.Background())
	if !errors.Is(err, git.ErrUserStagedChanges) {
		t.Fatalf("expected ErrUserStagedChanges, got %v", err)
	}
	if res.PausedReason == "" {
		t.Fatal("expected PausedReason to be populated")
	}
}

func TestRunOncePreventsConcurrentExecution(t *testing.T) {
	_, _, repo, gitDir := setupTempRepo(t)
	r := New(repo, gitDir, config.Default(), logger.NewConsoleOnly(&bytes.Buffer{}))
	r.running.Store(true)
	defer r.running.Store(false)

	if _, err := r.RunOnce(context.Background()); !errors.Is(err, ErrCycleInProgress) {
		t.Fatalf("expected ErrCycleInProgress, got %v", err)
	}
}

func TestPIDLockAcquireStopRelease(t *testing.T) {
	_, _, _, gitDir := setupTempRepo(t)
	if err := AcquirePIDLock(gitDir); err != nil {
		t.Fatalf("AcquirePIDLock failed: %v", err)
	}
	pid, alive := ReadRunningPID(gitDir)
	if !alive || pid != os.Getpid() {
		t.Fatalf("expected alive current PID, got pid=%d alive=%v", pid, alive)
	}

	if err := RequestStop(gitDir); err != nil {
		t.Fatalf("RequestStop failed: %v", err)
	}
	if !StopRequested(gitDir) {
		t.Fatal("expected StopRequested to return true")
	}

	ReleasePIDLock(gitDir)
	if _, alive := ReadRunningPID(gitDir); alive {
		t.Fatal("expected PID lock released")
	}
	if StopRequested(gitDir) {
		t.Fatal("expected stop sentinel removed on release")
	}
}

func TestRunOnceDryRunLeavesGitStateUntouched(t *testing.T) {
	repoDir, _, repo, gitDir := setupTempRepo(t)
	if err := os.WriteFile(filepath.Join(repoDir, "preview.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := New(repo, gitDir, config.Default(), logger.NewConsoleOnly(&bytes.Buffer{}))
	res, err := r.RunOnceWithOptions(context.Background(), RunOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if !res.DryRun {
		t.Fatal("expected res.DryRun == true")
	}
	if len(res.StagedFiles) != 1 || res.StagedFiles[0] != "preview.go" {
		t.Fatalf("expected only preview.go in dry-run, got %+v", res.StagedFiles)
	}
	if len(res.SkippedSensitive) != 1 || res.SkippedSensitive[0] != ".env" {
		t.Fatalf("expected .env skipped in dry-run, got %+v", res.SkippedSensitive)
	}
	if res.CommitMessage != "feat: add preview.go" {
		t.Fatalf("unexpected dry-run commit message: %q", res.CommitMessage)
	}
	if res.CommitHash != "" || res.Pushed {
		t.Fatalf("dry-run must not commit or push, got %+v", res)
	}

	st, err := repo.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.HasStaged() {
		t.Fatalf("dry-run must leave index clean, got staged: %+v", st.Staged)
	}
	if repo.HasCommits(context.Background()) {
		t.Fatal("dry-run must not create any commit")
	}
}

func TestRunOnceProtectsConfiguredBranch(t *testing.T) {
	repoDir, _, repo, gitDir := setupTempRepo(t)
	if err := os.WriteFile(filepath.Join(repoDir, "app.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.ProtectedBranches = []string{"main"}
	r := New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))

	res, err := r.RunOnce(context.Background())
	if !errors.Is(err, git.ErrProtectedBranch) {
		t.Fatalf("expected ErrProtectedBranch, got %v", err)
	}
	if res.CommitHash != "" || res.PausedReason == "" {
		t.Fatalf("expected paused with no commit, got %+v", res)
	}
	st, err := repo.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.HasStaged() {
		t.Fatalf("must not stage files on protected branch, got %+v", st.Staged)
	}
}

func TestRunOncePreCommitChecksPassAndFail(t *testing.T) {
	repoDir, _, repo, gitDir := setupTempRepo(t)
	target := filepath.Join(repoDir, "checked.go")
	if err := os.WriteFile(target, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Failing check must unstage files, keep working tree intact, and prevent commit.
	cfg := config.Default()
	cfg.AutoPush = false
	cfg.Checks = config.ChecksConfig{
		Enabled:        true,
		Commands:       []string{"exit 1"},
		TimeoutSeconds: 10,
	}
	r := New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))
	if _, err := r.RunOnce(context.Background()); err == nil {
		t.Fatal("expected failing pre-commit check error")
	}
	st, err := repo.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.HasStaged() {
		t.Fatalf("expected files unstaged after failed check, got %+v", st.Staged)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("working tree file must remain untouched: %v", err)
	}

	// Passing check allows commit to proceed.
	r.Config.Checks.Commands = []string{"exit 0"}
	res, err := r.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("expected passing pre-commit check to commit, got %v", err)
	}
	if res.CommitHash == "" {
		t.Fatal("expected commit hash after passing check")
	}
}

func TestPauseResumeAndAutoExpiry(t *testing.T) {
	repoDir, _, repo, gitDir := setupTempRepo(t)
	if err := os.WriteFile(filepath.Join(repoDir, "work.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pause indefinitely: RunOnce must return ErrRunnerPaused.
	if err := SetPaused(gitDir, 0, "refactoring"); err != nil {
		t.Fatalf("SetPaused failed: %v", err)
	}
	cfg := config.Default()
	cfg.AutoPush = false
	r := New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))
	if _, err := r.RunOnce(context.Background()); !errors.Is(err, ErrRunnerPaused) {
		t.Fatalf("expected ErrRunnerPaused, got %v", err)
	}

	// Resume clears pause and allows commit.
	if err := ClearPaused(gitDir); err != nil {
		t.Fatal(err)
	}
	if _, paused := ReadPauseState(gitDir); paused {
		t.Fatal("expected paused=false after ClearPaused")
	}

	// Timed pause auto-expires.
	if err := SetPaused(gitDir, 40*time.Millisecond, "quick"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(70 * time.Millisecond)
	if _, paused := ReadPauseState(gitDir); paused {
		t.Fatal("expected timed pause to auto-expire")
	}

	res, err := r.RunOnce(context.Background())
	if err != nil || res.CommitHash == "" {
		t.Fatalf("expected commit after resume/expiry, got %+v (%v)", res, err)
	}
}

func TestRunOnceSkipsOversizedFile(t *testing.T) {
	repoDir, _, repo, gitDir := setupTempRepo(t)
	if err := os.WriteFile(filepath.Join(repoDir, "huge.bin"), []byte(strings.Repeat("a", 500)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "ok.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.AutoPush = false
	r := New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))
	r.MaxFileSizeBytes = 100

	res, err := r.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}
	if len(res.SkippedLarge) != 1 || res.SkippedLarge[0] != "huge.bin" {
		t.Fatalf("expected huge.bin skipped as large, got %+v", res.SkippedLarge)
	}
	if len(res.StagedFiles) != 1 || res.StagedFiles[0] != "ok.go" {
		t.Fatalf("expected only ok.go staged, got %+v", res.StagedFiles)
	}
}
