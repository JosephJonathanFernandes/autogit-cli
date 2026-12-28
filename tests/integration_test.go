package tests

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
	"autogit/internal/memory"
	"autogit/internal/runner"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed in %s: %v\n%s", args, dir, err, string(out))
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

func setupIntegrationRepo(t *testing.T) (repoDir, bareRemote string, repo *git.Repository, gitDir string) {
	t.Helper()
	base := t.TempDir()
	t.Cleanup(func() { makeTreeWritable(base) })
	bareRemote = filepath.Join(base, "remote.git")
	repoDir = filepath.Join(base, "work")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, base, "init", "--bare", bareRemote)
	runGit(t, repoDir, "init", "-b", "main")
	runGit(t, repoDir, "config", "user.name", "AutoGit E2E")
	runGit(t, repoDir, "config", "user.email", "e2e@example.com")
	runGit(t, repoDir, "remote", "add", "origin", bareRemote)
	runGit(t, repoDir, "config", "remote.origin.receivepack", "git-receive-pack")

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

func TestEndToEndWatchCommitPushAndStop(t *testing.T) {
	repoDir, bareRemote, repo, gitDir := setupIntegrationRepo(t)
	cfg := config.Default()
	cfg.DebounceSeconds = 1

	var logBuf bytes.Buffer
	r := runner.New(repo, gitDir, cfg, logger.NewConsoleOnly(&logBuf))
	r.DebounceDur = 150 * time.Millisecond
	r.StopPollEvery = 50 * time.Millisecond
	r.PushBaseDelay = time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- r.Start(ctx)
	}()

	// Wait for PID lock to indicate watcher has started.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, alive := runner.ReadRunningPID(gitDir); alive {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)

	// Modify project file; expect automatic commit + push to bare remote.
	if err := os.WriteFile(filepath.Join(repoDir, "service.go"), []byte("package main\nfunc Run() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var remoteMsg string
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		cmd := exec.Command("git", "log", "-1", "--pretty=%s", "main")
		cmd.Dir = bareRemote
		out, err := cmd.Output()
		if err == nil && strings.TrimSpace(string(out)) != "" {
			remoteMsg = strings.TrimSpace(string(out))
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if remoteMsg != "feat: add service.go" {
		t.Fatalf("expected 'feat: add service.go' on bare remote, got %q\nlogs:\n%s", remoteMsg, logBuf.String())
	}

	// Signal graceful shutdown via stop sentinel.
	if err := runner.RequestStop(gitDir); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("runner.Start returned error on stop: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for runner.Start to shut down after stop sentinel")
	}
}

func TestEndToEndUserStagedChangesProtected(t *testing.T) {
	repoDir, _, repo, gitDir := setupIntegrationRepo(t)
	cfg := config.Default()

	if err := os.WriteFile(filepath.Join(repoDir, "user_staged.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", "user_staged.go")
	if err := os.WriteFile(filepath.Join(repoDir, "other.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := runner.New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))
	res, err := r.RunOnce(context.Background())
	if !errors.Is(err, git.ErrUserStagedChanges) {
		t.Fatalf("expected ErrUserStagedChanges, got %v", err)
	}
	if res.CommitHash != "" {
		t.Fatalf("must not create commit when user-staged changes exist, got hash %s", res.CommitHash)
	}
	st, err := repo.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Staged) != 1 || st.Staged[0].Path != "user_staged.go" {
		t.Fatalf("user staged file must remain untouched: %+v", st.Staged)
	}
}

func TestEndToEndSensitiveFileSkipped(t *testing.T) {
	repoDir, bareRemote, repo, gitDir := setupIntegrationRepo(t)
	cfg := config.Default()

	if err := os.WriteFile(filepath.Join(repoDir, ".env"), []byte("API_KEY=secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "app.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := runner.New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))
	r.PushBaseDelay = time.Millisecond

	res, err := r.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}
	if len(res.SkippedSensitive) != 1 || res.SkippedSensitive[0] != ".env" {
		t.Fatalf("expected .env skipped as sensitive, got %+v", res.SkippedSensitive)
	}
	files := runGit(t, bareRemote, "show", "--name-only", "--pretty=", "main")
	if strings.Contains(files, ".env") {
		t.Fatalf(".env must never be committed/pushed, committed files: %q", files)
	}
	if !strings.Contains(files, "app.go") {
		t.Fatalf("expected app.go committed, got %q", files)
	}
}

func TestEndToEndNonFastForwardPreservesLocalCommit(t *testing.T) {
	repoDir, bareRemote, repo, gitDir := setupIntegrationRepo(t)
	cfg := config.Default()
	r := runner.New(repo, gitDir, cfg, logger.NewConsoleOnly(&bytes.Buffer{}))
	r.PushBaseDelay = time.Millisecond

	// Initial shared commit.
	if err := os.WriteFile(filepath.Join(repoDir, "base.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunOnce(context.Background()); err != nil {
		t.Fatalf("initial RunOnce failed: %v", err)
	}

	// Advance remote from a separate clone.
	otherBase := t.TempDir()
	t.Cleanup(func() { makeTreeWritable(otherBase) })
	other := filepath.Join(otherBase, "other")
	runGit(t, otherBase, "clone", "-b", "main", "--upload-pack=git-upload-pack", bareRemote, other)
	runGit(t, other, "config", "user.name", "Other")
	runGit(t, other, "config", "user.email", "other@example.com")
	runGit(t, other, "config", "remote.origin.receivepack", "git-receive-pack")
	if err := os.WriteFile(filepath.Join(other, "remote.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, other, "add", "remote.go")
	runGit(t, other, "commit", "-m", "remote advance")
	runGit(t, other, "push", "origin", "main")

	// Trigger diverging local commit.
	if err := os.WriteFile(filepath.Join(repoDir, "local.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := r.RunOnce(context.Background())
	var pushErr *git.PushError
	if !errors.As(err, &pushErr) || pushErr.Kind != git.PushErrNonFastForward {
		t.Fatalf("expected PushErrNonFastForward, got %v", err)
	}
	if res.CommitHash == "" || res.Pushed {
		t.Fatalf("expected local commit preserved and Pushed=false, got %+v", res)
	}
	head := runGit(t, repoDir, "rev-parse", "--short", "HEAD")
	if head != res.CommitHash {
		t.Fatalf("local commit missing: head=%q expected=%q", head, res.CommitHash)
	}
}

func TestWatcherAndRepoMemoryCoexistence(t *testing.T) {
	memHome := t.TempDir()
	t.Setenv("AUTOGIT_HOME", memHome)

	repoDir, bareRemote, repo, gitDir := setupIntegrationRepo(t)
	cfg := config.Default()
	cfg.DebounceSeconds = 1

	var logBuf bytes.Buffer
	r := runner.New(repo, gitDir, cfg, logger.NewConsoleOnly(&logBuf))
	r.DebounceDur = 150 * time.Millisecond
	r.StopPollEvery = 50 * time.Millisecond
	r.PushBaseDelay = time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- r.Start(ctx)
	}()

	// Wait for watcher PID lock to appear.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, alive := runner.ReadRunningPID(gitDir); alive {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)

	// Concurrently ingest RepoMemory commands while modifying a file watched by AutoGit.
	dbPath, err := memory.DefaultDBPath()
	if err != nil {
		t.Fatal(err)
	}
	store, err := memory.Open(dbPath)
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer store.Close()

	memRes, err := memory.Ingest(ctx, store, memory.IngestInput{
		Command:   "go test ./...",
		Cwd:       repoDir,
		SessionID: "sess-coexist",
		Shell:     "powershell",
		Timestamp: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("memory.Ingest failed during watcher run: %v", err)
	}

	if err := os.WriteFile(filepath.Join(repoDir, "coexist.go"), []byte("package main\nfunc Coexist() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Verify AutoGit committed and pushed cleanly without leaking memory.db into the repo.
	var remoteFiles string
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		cmd := exec.Command("git", "show", "--name-only", "--pretty=", "main")
		cmd.Dir = bareRemote
		out, runErr := cmd.Output()
		if runErr == nil && strings.Contains(string(out), "coexist.go") {
			remoteFiles = string(out)
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(remoteFiles, "coexist.go") {
		t.Fatalf("expected coexist.go pushed to bare remote, got %q\nlogs:\n%s", remoteFiles, logBuf.String())
	}
	if strings.Contains(remoteFiles, "memory.db") {
		t.Fatalf("memory.db must never be committed to repository: %q", remoteFiles)
	}

	// Verify RepoMemory retained its isolated record.
	cmds, err := store.RecentCommands(ctx, memRes.Repository.ID, memory.ListOptions{Limit: 10})
	if err != nil || len(cmds) != 1 || cmds[0].Command != "go test ./..." {
		t.Fatalf("unexpected RepoMemory state during coexistence: %+v (err=%v)", cmds, err)
	}

	// Clean graceful stop.
	if err := runner.RequestStop(gitDir); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("runner.Start returned error on stop: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for runner.Start to shut down")
	}
}
