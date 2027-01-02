package memory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeTreeWritable(root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		_ = os.Chmod(p, 0o700)
		return nil
	})
}

func initTestRepo(t *testing.T, dir string, remoteURL string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	t.Cleanup(func() { makeTreeWritable(dir) })

	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
		}
	}

	run("init", "-b", "main")
	run("config", "user.name", "Test User")
	run("config", "user.email", "test@example.com")
	if remoteURL != "" {
		run("remote", "add", "origin", remoteURL)
	}

	readme := filepath.Join(dir, "README.md")
	if err := os.WriteFile(readme, []byte("# test\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	run("add", "--", "README.md")
	run("commit", "-m", "chore: initial commit")
	return dir
}

func openTestStore(t *testing.T) *SQLiteStore {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "memory.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dbPath, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestDefaultDBPathHonorsAutoGitHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)

	got, err := DefaultDBPath()
	if err != nil {
		t.Fatalf("DefaultDBPath() failed: %v", err)
	}
	want := filepath.Clean(filepath.Join(home, DefaultDBFileName))
	if got != want {
		t.Fatalf("DefaultDBPath() = %q, want %q", got, want)
	}

	custom := filepath.Join(t.TempDir(), "custom.db")
	resolved, err := ResolveDBPath(custom)
	if err != nil {
		t.Fatalf("ResolveDBPath() failed: %v", err)
	}
	if resolved != filepath.Clean(custom) {
		t.Fatalf("ResolveDBPath() = %q, want %q", resolved, filepath.Clean(custom))
	}
}

func TestMigrationsIdempotentAndFTS5Verified(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "memory.db")

	s1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	ctx := context.Background()
	v1, err := s1.SchemaVersion(ctx)
	if err != nil {
		_ = s1.Close()
		t.Fatalf("SchemaVersion failed: %v", err)
	}
	if v1 != LatestSchemaVersion() {
		_ = s1.Close()
		t.Fatalf("expected schema version %d, got %d", LatestSchemaVersion(), v1)
	}
	ftsFirst := s1.FTS5Enabled()
	t.Logf("SQLite FTS5 enabled: %v", ftsFirst)

	if ftsFirst {
		repoDir := initTestRepo(t, filepath.Join(t.TempDir(), "fts-repo"), "")
		res, err := Ingest(ctx, s1, IngestInput{
			Command:   "go test ./internal/memory",
			Cwd:       repoDir,
			SessionID: "sess-fts",
			Shell:     "pwsh",
			Timestamp: time.Now().UTC(),
		})
		if err != nil {
			_ = s1.Close()
			t.Fatalf("Ingest failed: %v", err)
		}
		var matches int
		if err := s1.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM commands_fts WHERE commands_fts MATCH 'internal'`).Scan(&matches); err != nil {
			_ = s1.Close()
			t.Fatalf("FTS5 query failed: %v", err)
		}
		if matches != 1 || res.Command == nil {
			_ = s1.Close()
			t.Fatalf("expected 1 FTS5 match, got %d", matches)
		}
	}

	if err := s1.Close(); err != nil {
		t.Fatalf("close s1: %v", err)
	}

	// Reopening must be idempotent and preserve schema version and FTS5 status.
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("second Open failed: %v", err)
	}
	defer s2.Close()

	v2, err := s2.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion on reopen failed: %v", err)
	}
	if v2 != v1 {
		t.Fatalf("expected idempotent schema version %d, got %d", v1, v2)
	}
	if s2.FTS5Enabled() != ftsFirst {
		t.Fatalf("FTS5Enabled changed across reopen: %v -> %v", ftsFirst, s2.FTS5Enabled())
	}
}

func TestMultiRepositoryStrictIsolation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	autoGitDir := initTestRepo(t, filepath.Join(base, "autogit"), "")
	saralDir := initTestRepo(t, filepath.Join(base, "saralsahay"), "")
	cdagDir := initTestRepo(t, filepath.Join(base, "cdag-cosched-sim"), "")

	now := time.Now().UTC()
	entries := []struct {
		dir string
		cmd string
	}{
		{autoGitDir, "go test ./..."},
		{autoGitDir, "go vet ./..."},
		{autoGitDir, "go build ./cmd/autogit"},
		{saralDir, "python app.py"},
		{saralDir, "pip install -r requirements.txt"},
		{cdagDir, "cmake --build build"},
		{cdagDir, "ctest --test-dir build"},
	}

	repoIDs := make(map[string]int64)
	for i, e := range entries {
		res, err := Ingest(ctx, store, IngestInput{
			Command:   e.cmd,
			Cwd:       e.dir,
			SessionID: "sess-1",
			Shell:     "pwsh",
			Timestamp: now.Add(time.Duration(i) * 5 * time.Second),
		})
		if err != nil {
			t.Fatalf("Ingest(%q in %s) failed: %v", e.cmd, e.dir, err)
		}
		repoIDs[e.dir] = res.Repository.ID
	}

	if repoIDs[autoGitDir] == repoIDs[saralDir] || repoIDs[autoGitDir] == repoIDs[cdagDir] || repoIDs[saralDir] == repoIDs[cdagDir] {
		t.Fatalf("expected distinct repo IDs, got %+v", repoIDs)
	}

	agCmds, err := store.RecentCommands(ctx, repoIDs[autoGitDir], ListOptions{Limit: 20})
	if err != nil {
		t.Fatalf("RecentCommands(autogit) failed: %v", err)
	}
	if len(agCmds) != 3 {
		t.Fatalf("expected 3 autogit commands, got %d", len(agCmds))
	}
	for _, c := range agCmds {
		if strings.Contains(c.Command, "python") || strings.Contains(c.Command, "cmake") {
			t.Fatalf("cross-repo leakage detected in autogit: %q", c.Command)
		}
	}

	// Cross-repo GetCommandByID must return ErrNotFound.
	if _, err := store.GetCommandByID(ctx, repoIDs[saralDir], agCmds[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-repo command lookup, got %v", err)
	}
}

func TestBranchChangeKeepsSameRepositoryID(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	repoDir := initTestRepo(t, filepath.Join(t.TempDir(), "branch-repo"), "")

	r1, err := Ingest(ctx, store, IngestInput{
		Command:   "go test ./...",
		Cwd:       repoDir,
		SessionID: "sess-branch",
		Timestamp: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("first Ingest failed: %v", err)
	}
	if r1.Command.Branch != "main" {
		t.Fatalf("expected branch main, got %q", r1.Command.Branch)
	}

	cmd := exec.Command("git", "checkout", "-b", "feature/test-branch")
	cmd.Dir = repoDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git checkout -b failed: %v\n%s", err, string(out))
	}

	r2, err := Ingest(ctx, store, IngestInput{
		Command:   "go vet ./...",
		Cwd:       repoDir,
		SessionID: "sess-branch",
		Timestamp: time.Now().UTC().Add(5 * time.Second),
	})
	if err != nil {
		t.Fatalf("second Ingest failed: %v", err)
	}
	if r2.Repository.ID != r1.Repository.ID {
		t.Fatalf("branch switch created new repo_id: %d -> %d", r1.Repository.ID, r2.Repository.ID)
	}
	if r2.Command.Branch != "feature/test-branch" {
		t.Fatalf("expected branch feature/test-branch, got %q", r2.Command.Branch)
	}
}

func TestWorktreesRemainDistinctContexts(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()
	mainDir := initTestRepo(t, filepath.Join(base, "repo-main"), "")
	wtDir := filepath.Join(base, "repo-wt")
	t.Cleanup(func() { makeTreeWritable(wtDir) })

	cmd := exec.Command("git", "worktree", "add", "-b", "wt-branch", wtDir)
	cmd.Dir = mainDir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add failed: %v\n%s", err, string(out))
	}

	rMain, err := Ingest(ctx, store, IngestInput{
		Command:   "go test ./internal/git",
		Cwd:       mainDir,
		Timestamp: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Ingest main worktree failed: %v", err)
	}
	rWT, err := Ingest(ctx, store, IngestInput{
		Command:   "go test ./internal/memory",
		Cwd:       wtDir,
		Timestamp: time.Now().UTC().Add(time.Second),
	})
	if err != nil {
		t.Fatalf("Ingest secondary worktree failed: %v", err)
	}

	if rMain.Repository.ID == rWT.Repository.ID {
		t.Fatalf("expected distinct repo IDs for separate worktrees, both got %d", rMain.Repository.ID)
	}

	wtCmds, err := store.RecentCommands(ctx, rWT.Repository.ID, ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("RecentCommands(wt) failed: %v", err)
	}
	if len(wtCmds) != 1 || wtCmds[0].Command != "go test ./internal/memory" {
		t.Fatalf("unexpected worktree commands: %+v", wtCmds)
	}
}

func TestSharedRemoteClonesDoNotAutoMergeAndExplicitRelocation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()
	remoteURL := "https://github.com/example/shared-repo.git"

	cloneA := initTestRepo(t, filepath.Join(base, "clone-a"), remoteURL)
	cloneB := initTestRepo(t, filepath.Join(base, "clone-b"), remoteURL)

	resA, err := Ingest(ctx, store, IngestInput{
		Command:   "go test ./...",
		Cwd:       cloneA,
		Timestamp: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Ingest cloneA failed: %v", err)
	}
	resB, err := Ingest(ctx, store, IngestInput{
		Command:   "go build ./...",
		Cwd:       cloneB,
		Timestamp: time.Now().UTC().Add(2 * time.Second),
	})
	if err != nil {
		t.Fatalf("Ingest cloneB failed: %v", err)
	}

	if resA.Repository.ID == resB.Repository.ID {
		t.Fatalf("shared remote clones must NOT auto-merge; both got repo_id=%d", resA.Repository.ID)
	}

	candidates, err := store.FindRelocationCandidates(ctx, remoteURL)
	if err != nil {
		t.Fatalf("FindRelocationCandidates failed: %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("expected 2 relocation candidates, got %d", len(candidates))
	}

	// Relocating onto an already-tracked path must fail safely.
	if _, err := store.RelocateRepository(ctx, resA.Repository.ID, cloneB); !errors.Is(err, ErrTargetPathExists) {
		t.Fatalf("expected ErrTargetPathExists, got %v", err)
	}

	// Explicit relocation to a new unused path preserves repo_id and history.
	movedPath := filepath.Join(base, "clone-a-moved")
	if err := os.Rename(cloneA, movedPath); err != nil {
		t.Fatalf("rename cloneA: %v", err)
	}
	t.Cleanup(func() { makeTreeWritable(movedPath) })

	relocated, err := store.RelocateRepository(ctx, resA.Repository.ID, movedPath)
	if err != nil {
		t.Fatalf("RelocateRepository failed: %v", err)
	}
	if relocated.ID != resA.Repository.ID {
		t.Fatalf("relocation changed repo_id: %d -> %d", resA.Repository.ID, relocated.ID)
	}
	cnt, err := store.CountCommands(ctx, relocated.ID)
	if err != nil || cnt != 1 {
		t.Fatalf("expected 1 preserved command after relocation, got %d (err=%v)", cnt, err)
	}
}

func TestOutsideGitRepoRejected(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	nonGitDir := t.TempDir()

	_, err := Ingest(ctx, store, IngestInput{
		Command: "echo hello",
		Cwd:     nonGitDir,
	})
	if !errors.Is(err, ErrNotInGitRepo) {
		t.Fatalf("expected ErrNotInGitRepo, got %v", err)
	}
}

func TestFailedCommandsMultilineAndTruncation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	repoDir := initTestRepo(t, filepath.Join(t.TempDir(), "cmd-repo"), "")
	now := time.Now().UTC()

	multiline := "go test ./...\nif ($LASTEXITCODE -ne 0) {\n  Write-Error 'fail'\n}"
	resOK, err := Ingest(ctx, store, IngestInput{
		Command:   multiline,
		Cwd:       repoDir,
		ExitCode:  0,
		Timestamp: now,
	})
	if err != nil {
		t.Fatalf("Ingest multiline failed: %v", err)
	}
	if resOK.Command.Command != multiline {
		t.Fatalf("multiline command altered:\ngot:  %q\nwant: %q", resOK.Command.Command, multiline)
	}

	resFail, err := Ingest(ctx, store, IngestInput{
		Command:          "go build ./broken --extra-flag",
		Cwd:              repoDir,
		ExitCode:         2,
		Timestamp:        now.Add(5 * time.Second),
		MaxCommandLength: 10,
	})
	if err != nil {
		t.Fatalf("Ingest failed cmd failed: %v", err)
	}
	if !resFail.Truncated || len([]rune(resFail.Command.Command)) != 10 {
		t.Fatalf("expected truncation to 10 runes, got truncated=%v cmd=%q", resFail.Truncated, resFail.Command.Command)
	}

	all, err := store.RecentCommands(ctx, resOK.Repository.ID, ListOptions{Limit: 10})
	if err != nil || len(all) != 2 {
		t.Fatalf("expected 2 commands, got %d (err=%v)", len(all), err)
	}
	okOnly, err := store.RecentCommands(ctx, resOK.Repository.ID, ListOptions{Limit: 10, SuccessOnly: true})
	if err != nil || len(okOnly) != 1 || okOnly[0].ExitCode != 0 {
		t.Fatalf("expected 1 successful command, got %+v (err=%v)", okOnly, err)
	}
	failOnly, err := store.RecentCommands(ctx, resOK.Repository.ID, ListOptions{Limit: 10, FailedOnly: true})
	if err != nil || len(failOnly) != 1 || failOnly[0].ExitCode == 0 {
		t.Fatalf("expected 1 failed command, got %+v (err=%v)", failOnly, err)
	}
}

func TestDuplicateCaptureSuppression(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	repoDir := initTestRepo(t, filepath.Join(t.TempDir(), "dup-repo"), "")
	now := time.Now().UTC()

	r1, err := Ingest(ctx, store, IngestInput{
		Command:   "go vet ./...",
		Cwd:       repoDir,
		ExitCode:  0,
		SessionID: "sess-dup",
		Shell:     "pwsh",
		Timestamp: now,
	})
	if err != nil || r1.Duplicate {
		t.Fatalf("first ingest unexpected: res=%+v err=%v", r1, err)
	}

	// Same session, command, cwd, exit code within dedup window -> suppressed.
	r2, err := Ingest(ctx, store, IngestInput{
		Command:   "go vet ./...",
		Cwd:       repoDir,
		ExitCode:  0,
		SessionID: "sess-dup",
		Shell:     "pwsh",
		Timestamp: now.Add(500 * time.Millisecond),
	})
	if err != nil || !r2.Duplicate {
		t.Fatalf("expected duplicate suppression, got res=%+v err=%v", r2, err)
	}

	// Outside dedup window -> stored.
	r3, err := Ingest(ctx, store, IngestInput{
		Command:   "go vet ./...",
		Cwd:       repoDir,
		ExitCode:  0,
		SessionID: "sess-dup",
		Shell:     "pwsh",
		Timestamp: now.Add(10 * time.Second),
	})
	if err != nil || r3.Duplicate {
		t.Fatalf("expected non-duplicate after window, got res=%+v err=%v", r3, err)
	}

	cnt, err := store.CountCommands(ctx, r1.Repository.ID)
	if err != nil || cnt != 2 {
		t.Fatalf("expected 2 stored commands, got %d (err=%v)", cnt, err)
	}
}

func TestCanonicalPathNormalization(t *testing.T) {
	dir := t.TempDir()
	got, err := NormalizeCanonicalPath(dir + string(filepath.Separator))
	if err != nil {
		t.Fatalf("NormalizeCanonicalPath failed: %v", err)
	}
	if strings.Contains(got, `\`) {
		t.Fatalf("expected forward slashes, got %q", got)
	}
	if runtime.GOOS == "windows" && got != strings.ToLower(got) {
		t.Fatalf("expected lowercase canonical path on Windows, got %q", got)
	}
}

func TestOpenInvalidDBPathErrorsCleanly(t *testing.T) {
	// Using an existing regular file as the parent directory must fail cleanly.
	blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(blockingFile, "memory.db")); err == nil {
		t.Fatal("expected Open error when parent path is a file")
	}
}

func TestConcurrentIngestion(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()
	repo1 := initTestRepo(t, filepath.Join(base, "repo-1"), "")
	repo2 := initTestRepo(t, filepath.Join(base, "repo-2"), "")

	const perRepo = 10
	var wg sync.WaitGroup
	errCh := make(chan error, perRepo*2)
	baseTime := time.Now().UTC()

	for i := 0; i < perRepo; i++ {
		i := i
		for _, repo := range []string{repo1, repo2} {
			repo := repo
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := Ingest(ctx, store, IngestInput{
					Command:   fmt.Sprintf("go test ./pkg/%d", i),
					Cwd:       repo,
					SessionID: fmt.Sprintf("sess-%d", i),
					Shell:     "pwsh",
					Timestamp: baseTime.Add(time.Duration(i) * time.Second),
				})
				if err != nil {
					errCh <- err
				}
			}()
		}
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent Ingest error: %v", err)
	}

	repos, err := store.ListRepositories(ctx)
	if err != nil {
		t.Fatalf("ListRepositories failed: %v", err)
	}
	if len(repos) != 2 {
		t.Fatalf("expected 2 repos, got %d", len(repos))
	}
	for _, r := range repos {
		cnt, err := store.CountCommands(ctx, r.ID)
		if err != nil {
			t.Fatalf("CountCommands(%d) failed: %v", r.ID, err)
		}
		if cnt != perRepo {
			t.Fatalf("repo %s expected %d commands, got %d", r.DisplayName, perRepo, cnt)
		}
	}
}
