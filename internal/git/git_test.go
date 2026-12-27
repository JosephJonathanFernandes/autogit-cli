package git

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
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

func initTestRepo(t *testing.T) (repoDir string, bareRemote string) {
	t.Helper()
	base := t.TempDir()
	t.Cleanup(func() { makeTreeWritable(base) })
	bareRemote = filepath.Join(base, "remote.git")
	repoDir = filepath.Join(base, "work")

	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, base, "init", "--bare", bareRemote)
	runTestGit(t, repoDir, "init", "-b", "main")
	runTestGit(t, repoDir, "config", "user.name", "AutoGit Test")
	runTestGit(t, repoDir, "config", "user.email", "autogit@example.com")
	runTestGit(t, repoDir, "remote", "add", "origin", bareRemote)
	runTestGit(t, repoDir, "config", "remote.origin.receivepack", "git-receive-pack")
	return repoDir, bareRemote
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOpenValidAndInvalidRepo(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)

	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatalf("Open(valid repo) failed: %v", err)
	}
	if !strings.EqualFold(filepath.Clean(repo.Root), filepath.Clean(repoDir)) {
		t.Fatalf("unexpected repo root: got %q want %q", repo.Root, repoDir)
	}

	nonRepo := t.TempDir()
	if _, err := Open(ctx, nonRepo); !errors.Is(err, ErrNotARepository) {
		t.Fatalf("expected ErrNotARepository, got %v", err)
	}
}

func TestCurrentBranchUnbornAndCommitted(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	branch, err := repo.CurrentBranch(ctx)
	if err != nil {
		t.Fatalf("CurrentBranch (unborn) failed: %v", err)
	}
	if branch != "main" {
		t.Fatalf("expected main, got %q", branch)
	}

	writeTestFile(t, filepath.Join(repoDir, "README.md"), "# hello\n")
	runTestGit(t, repoDir, "add", "README.md")
	runTestGit(t, repoDir, "commit", "-m", "initial")

	branch, err = repo.CurrentBranch(ctx)
	if err != nil || branch != "main" {
		t.Fatalf("CurrentBranch (committed) got %q, %v", branch, err)
	}
}

func TestStatusSeparatesStagedUnstagedUntracked(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(repoDir, "a.txt"), "v1\n")
	writeTestFile(t, filepath.Join(repoDir, "b.txt"), "v1\n")
	runTestGit(t, repoDir, "add", ".")
	runTestGit(t, repoDir, "commit", "-m", "init")

	writeTestFile(t, filepath.Join(repoDir, "a.txt"), "v2\n")
	runTestGit(t, repoDir, "add", "a.txt")
	writeTestFile(t, filepath.Join(repoDir, "b.txt"), "v2\n")
	writeTestFile(t, filepath.Join(repoDir, "c.txt"), "new\n")

	st, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Staged) != 1 || st.Staged[0].Path != "a.txt" {
		t.Fatalf("unexpected staged: %+v", st.Staged)
	}
	if len(st.Unstaged) != 1 || st.Unstaged[0].Path != "b.txt" {
		t.Fatalf("unexpected unstaged: %+v", st.Unstaged)
	}
	if len(st.Untracked) != 1 || st.Untracked[0].Path != "c.txt" {
		t.Fatalf("unexpected untracked: %+v", st.Untracked)
	}
}

func TestStageEligibleProtectsUserStagedChanges(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(repoDir, "user.txt"), "user change\n")
	runTestGit(t, repoDir, "add", "user.txt")
	writeTestFile(t, filepath.Join(repoDir, "other.txt"), "other change\n")

	_, err = repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}})
	if !errors.Is(err, ErrUserStagedChanges) {
		t.Fatalf("expected ErrUserStagedChanges, got %v", err)
	}

	st, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Staged) != 1 || st.Staged[0].Path != "user.txt" {
		t.Fatalf("user staged file must remain untouched, got %+v", st.Staged)
	}
	if len(st.Untracked) != 1 || st.Untracked[0].Path != "other.txt" {
		t.Fatalf("other file must not be staged when paused, got %+v", st.Untracked)
	}
}

func TestStageEligibleRespectsGitignoreSensitiveAndWatchDir(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)

	writeTestFile(t, filepath.Join(repoDir, ".gitignore"), "ignored.log\n")
	writeTestFile(t, filepath.Join(repoDir, "sub", "keep.go"), "package sub\n")
	writeTestFile(t, filepath.Join(repoDir, "sub", ".env"), "SECRET=123\n")
	writeTestFile(t, filepath.Join(repoDir, "sub", "server.pem"), "KEY\n")
	writeTestFile(t, filepath.Join(repoDir, "sub", "id_rsa"), "KEY\n")
	writeTestFile(t, filepath.Join(repoDir, "sub", "temp.tmp"), "tmp\n")
	writeTestFile(t, filepath.Join(repoDir, "ignored.log"), "noise\n")
	writeTestFile(t, filepath.Join(repoDir, "outside.go"), "package root\n")

	subDir := filepath.Join(repoDir, "sub")
	repo, err := Open(ctx, subDir)
	if err != nil {
		t.Fatal(err)
	}

	res, err := repo.StageEligible(ctx, StageOptions{
		WatchPaths:        []string{"."},
		IgnorePatterns:    []string{".git", "node_modules"},
		SensitivePatterns: []string{".env", "*.pem", "id_rsa"},
	})
	if err != nil {
		t.Fatalf("StageEligible failed: %v", err)
	}

	if len(res.Staged) != 1 || res.Staged[0] != "sub/keep.go" {
		t.Fatalf("expected only sub/keep.go staged, got %+v", res.Staged)
	}
	if len(res.SkippedSensitive) != 3 {
		t.Fatalf("expected 3 skipped sensitive files, got %+v", res.SkippedSensitive)
	}
	if len(res.SkippedOutside) == 0 {
		t.Fatalf("expected outside files skipped, got %+v", res.SkippedOutside)
	}
}

func TestCommitPreventsEmptyCommitAndReturnsHash(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := repo.Commit(ctx, "chore: empty"); !errors.Is(err, ErrNothingToCommit) {
		t.Fatalf("expected ErrNothingToCommit, got %v", err)
	}

	writeTestFile(t, filepath.Join(repoDir, "main.go"), "package main\nfunc main() {}\n")
	if _, err := repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}}); err != nil {
		t.Fatal(err)
	}

	hash, err := repo.Commit(ctx, "feat: add main.go")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if hash == "" {
		t.Fatal("expected non-empty commit hash")
	}

	// Second commit with no staged changes must fail cleanly.
	if _, err := repo.Commit(ctx, "chore: duplicate"); !errors.Is(err, ErrNothingToCommit) {
		t.Fatalf("expected ErrNothingToCommit on duplicate, got %v", err)
	}
}

func TestPushSuccessAndNonFastForwardPreservesLocalCommit(t *testing.T) {
	ctx := context.Background()
	repoDir, bareRemote := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(repoDir, "app.go"), "package main\n")
	if _, err := repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Commit(ctx, "feat: add app.go"); err != nil {
		t.Fatal(err)
	}

	if err := repo.PushWithRetry(ctx, "origin", "main", PushOptions{MaxRetries: 1, BaseDelay: time.Millisecond}); err != nil {
		t.Fatalf("initial PushWithRetry failed: %v", err)
	}

	// Clone remote into a second directory and advance main.
	otherBase := t.TempDir()
	t.Cleanup(func() { makeTreeWritable(otherBase) })
	otherDir := filepath.Join(otherBase, "other")
	runTestGit(t, otherBase, "clone", "-b", "main", "--upload-pack=git-upload-pack", bareRemote, otherDir)
	runTestGit(t, otherDir, "config", "user.name", "Other Dev")
	runTestGit(t, otherDir, "config", "user.email", "other@example.com")
	runTestGit(t, otherDir, "config", "remote.origin.receivepack", "git-receive-pack")
	writeTestFile(t, filepath.Join(otherDir, "remote.txt"), "from remote\n")
	runTestGit(t, otherDir, "add", "remote.txt")
	runTestGit(t, otherDir, "commit", "-m", "remote commit")
	runTestGit(t, otherDir, "push", "origin", "main")

	// Make a diverging local commit.
	writeTestFile(t, filepath.Join(repoDir, "local.txt"), "from local\n")
	if _, err := repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}}); err != nil {
		t.Fatal(err)
	}
	localHash, err := repo.Commit(ctx, "feat: add local.txt")
	if err != nil {
		t.Fatal(err)
	}

	err = repo.PushWithRetry(ctx, "origin", "main", PushOptions{MaxRetries: 2, BaseDelay: time.Millisecond})
	var pushErr *PushError
	if !errors.As(err, &pushErr) {
		t.Fatalf("expected *PushError, got %v", err)
	}
	if pushErr.Kind != PushErrNonFastForward {
		t.Fatalf("expected PushErrNonFastForward, got %q (%v)", pushErr.Kind, pushErr)
	}
	if pushErr.Retryable {
		t.Fatal("non-fast-forward error must not be retryable")
	}

	// Verify local commit is preserved.
	headHash := runTestGit(t, repoDir, "rev-parse", "--short", "HEAD")
	if headHash != localHash {
		t.Fatalf("local commit was not preserved: got %q, want %q", headHash, localHash)
	}
}

func TestClassifyPushError(t *testing.T) {
	tests := []struct {
		name      string
		stderr    string
		wantKind  PushErrorKind
		retryable bool
	}{
		{
			name:      "auth failure",
			stderr:    "fatal: Authentication failed for 'https://github.com/u/r.git/'",
			wantKind:  PushErrAuth,
			retryable: false,
		},
		{
			name:      "permission denied publickey",
			stderr:    "git@github.com: Permission denied (publickey).",
			wantKind:  PushErrAuth,
			retryable: false,
		},
		{
			name:      "non fast forward",
			stderr:    "! [rejected] main -> main (non-fast-forward)",
			wantKind:  PushErrNonFastForward,
			retryable: false,
		},
		{
			name:      "network timeout",
			stderr:    "fatal: unable to access 'https://example.com/r.git/': Connection timed out",
			wantKind:  PushErrNetwork,
			retryable: true,
		},
		{
			name:      "missing remote",
			stderr:    "fatal: 'missing' does not appear to be a git repository",
			wantKind:  PushErrNoRemote,
			retryable: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pe := ClassifyPushError(tc.stderr)
			if pe.Kind != tc.wantKind {
				t.Fatalf("got kind %q, want %q", pe.Kind, tc.wantKind)
			}
			if pe.Retryable != tc.retryable {
				t.Fatalf("got retryable=%v, want %v", pe.Retryable, tc.retryable)
			}
		})
	}
}

func TestBackoffDelayBounded(t *testing.T) {
	base := 100 * time.Millisecond
	maxD := 500 * time.Millisecond
	if got := backoffDelay(base, maxD, 0); got != 100*time.Millisecond {
		t.Fatalf("retry 0: got %v", got)
	}
	if got := backoffDelay(base, maxD, 1); got != 200*time.Millisecond {
		t.Fatalf("retry 1: got %v", got)
	}
	if got := backoffDelay(base, maxD, 2); got != 400*time.Millisecond {
		t.Fatalf("retry 2: got %v", got)
	}
	if got := backoffDelay(base, maxD, 3); got != 500*time.Millisecond {
		t.Fatalf("retry 3 should cap at %v, got %v", maxD, got)
	}
}

func TestUnstageFilesPreservesWorkingTree(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(repoDir, "draft.txt")
	writeTestFile(t, target, "keep me\n")
	if _, err := repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UnstageFiles(ctx, []string{"draft.txt"}); err != nil {
		t.Fatalf("UnstageFiles failed: %v", err)
	}

	st, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.HasStaged() {
		t.Fatalf("expected no staged files, got %+v", st.Staged)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "keep me\n" {
		t.Fatalf("working tree file was damaged: %q, err=%v", string(data), err)
	}
}

func TestAutoGitIgnoreParsingAndStaging(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(repoDir, ".autogitignore"), "# ignore scratch\nscratch\n*.bak\n\n")
	writeTestFile(t, filepath.Join(repoDir, "scratch", "notes.txt"), "skip\n")
	writeTestFile(t, filepath.Join(repoDir, "old.bak"), "skip\n")
	writeTestFile(t, filepath.Join(repoDir, "keep.go"), "package main\n")

	extra, err := LoadAutoGitIgnore(repoDir)
	if err != nil {
		t.Fatalf("LoadAutoGitIgnore failed: %v", err)
	}
	if len(extra) != 2 || extra[0] != "scratch" || extra[1] != "*.bak" {
		t.Fatalf("unexpected patterns: %v", extra)
	}

	merged := MergeIgnorePatterns([]string{".git", "scratch"}, extra)
	if len(merged) != 3 {
		t.Fatalf("expected deduplicated merge of 3 patterns, got %v", merged)
	}

	res, err := repo.StageEligible(ctx, StageOptions{
		WatchPaths:     []string{"."},
		IgnorePatterns: merged,
	})
	if err != nil {
		t.Fatalf("StageEligible failed: %v", err)
	}
	for _, s := range res.Staged {
		if strings.Contains(s, "scratch") || strings.HasSuffix(s, ".bak") {
			t.Fatalf("file matching .autogitignore must not be staged: %s", s)
		}
	}
	if len(res.SkippedIgnored) != 2 {
		t.Fatalf("expected 2 ignored files, got %+v", res.SkippedIgnored)
	}

	// Append deduplicates existing patterns and writes new ones.
	added, err := AppendAutoGitIgnore(repoDir, []string{"scratch", "*.log", "tmp/"})
	if err != nil {
		t.Fatalf("AppendAutoGitIgnore failed: %v", err)
	}
	if len(added) != 2 || added[0] != "*.log" || added[1] != "tmp/" {
		t.Fatalf("unexpected added patterns: %v", added)
	}
}

func TestIsProtectedBranchAndConfigValue(t *testing.T) {
	patterns := []string{"main", "release/*"}
	if !IsProtectedBranch("main", patterns) {
		t.Fatal("expected main to be protected")
	}
	if !IsProtectedBranch("release/v1.0", patterns) {
		t.Fatal("expected release/v1.0 to be protected")
	}
	if IsProtectedBranch("feature/login", patterns) {
		t.Fatal("expected feature/login not to be protected")
	}

	repoDir, _ := initTestRepo(t)
	repo, err := Open(context.Background(), repoDir)
	if err != nil {
		t.Fatal(err)
	}
	name, err := repo.ConfigValue(context.Background(), "user.name")
	if err != nil || name != "AutoGit Test" {
		t.Fatalf("expected user.name 'AutoGit Test', got %q (%v)", name, err)
	}
	missing, err := repo.ConfigValue(context.Background(), "autogit.nonexistent")
	if err != nil || missing != "" {
		t.Fatalf("expected empty string and nil err for missing key, got %q (%v)", missing, err)
	}
}

func TestStageEligibleSkipsOversizedFile(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(repoDir, "small.txt"), "ok\n")
	writeTestFile(t, filepath.Join(repoDir, "big.bin"), strings.Repeat("x", 2048))

	res, err := repo.StageEligible(ctx, StageOptions{
		WatchPaths:       []string{"."},
		MaxFileSizeBytes: 512,
	})
	if err != nil {
		t.Fatalf("StageEligible failed: %v", err)
	}
	if len(res.Staged) != 1 || res.Staged[0] != "small.txt" {
		t.Fatalf("expected only small.txt staged, got %+v", res.Staged)
	}
	if len(res.SkippedLarge) != 1 || res.SkippedLarge[0] != "big.bin" {
		t.Fatalf("expected big.bin skipped as large, got %+v", res.SkippedLarge)
	}
}

func TestUndoLastCommitSafeAndRefusesPushed(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initTestRepo(t)
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	firstPath := filepath.Join(repoDir, "first.go")
	writeTestFile(t, firstPath, "package main\n")
	if _, err := repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Commit(ctx, "feat: add first.go"); err != nil {
		t.Fatal(err)
	}
	if err := repo.PushWithRetry(ctx, "origin", "main", PushOptions{MaxRetries: 1, BaseDelay: time.Millisecond}); err != nil {
		t.Fatal(err)
	}

	// Refuses to undo pushed commit.
	if _, err := repo.UndoLastCommit(ctx, "origin", "main"); !errors.Is(err, ErrCommitAlreadyPushed) {
		t.Fatalf("expected ErrCommitAlreadyPushed, got %v", err)
	}

	// Create local unpushed commit and undo it safely.
	secondPath := filepath.Join(repoDir, "second.go")
	writeTestFile(t, secondPath, "package main // keep\n")
	if _, err := repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Commit(ctx, "feat: add second.go"); err != nil {
		t.Fatal(err)
	}

	undone, err := repo.UndoLastCommit(ctx, "origin", "main")
	if err != nil {
		t.Fatalf("UndoLastCommit failed: %v", err)
	}
	if undone.UndoneSubject != "feat: add second.go" {
		t.Fatalf("unexpected undone subject: %q", undone.UndoneSubject)
	}
	data, err := os.ReadFile(secondPath)
	if err != nil || string(data) != "package main // keep\n" {
		t.Fatalf("working tree file must remain intact after undo: %q (%v)", string(data), err)
	}
}

func TestAheadBehindFetchPullFFOnlyAndHistory(t *testing.T) {
	ctx := context.Background()
	repoDir, bareRemote := initTestRepo(t)
	runTestGit(t, repoDir, "config", "remote.origin.uploadpack", "git-upload-pack")
	repo, err := Open(ctx, repoDir)
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(repoDir, "a.go"), "package main\n")
	if _, err := repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Commit(ctx, "feat: add a.go"); err != nil {
		t.Fatal(err)
	}
	if err := repo.PushWithRetry(ctx, "origin", "main", PushOptions{MaxRetries: 1, BaseDelay: time.Millisecond}); err != nil {
		t.Fatal(err)
	}

	// Add a second local-only commit.
	writeTestFile(t, filepath.Join(repoDir, "b.go"), "package main\n")
	if _, err := repo.StageEligible(ctx, StageOptions{WatchPaths: []string{"."}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Commit(ctx, "feat: add b.go"); err != nil {
		t.Fatal(err)
	}

	ahead, behind, hasUp, err := repo.AheadBehind(ctx, "origin", "main")
	if err != nil || !hasUp || ahead != 1 || behind != 0 {
		t.Fatalf("expected ahead=1 behind=0 hasUp=true, got %d %d %v (%v)", ahead, behind, hasUp, err)
	}

	entries, err := repo.RecentHistory(ctx, "origin", "main", 5)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 history entries, got %+v (%v)", entries, err)
	}
	if entries[0].Pushed || !entries[1].Pushed {
		t.Fatalf("expected newest local and older pushed, got %+v", entries)
	}

	// Push b.go, advance remote from clone, fetch and ff-only pull.
	if err := repo.PushWithRetry(ctx, "origin", "main", PushOptions{MaxRetries: 1, BaseDelay: time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	otherBase := t.TempDir()
	t.Cleanup(func() { makeTreeWritable(otherBase) })
	other := filepath.Join(otherBase, "other")
	runTestGit(t, otherBase, "clone", "-b", "main", "--upload-pack=git-upload-pack", bareRemote, other)
	runTestGit(t, other, "config", "user.name", "Other")
	runTestGit(t, other, "config", "user.email", "other@example.com")
	runTestGit(t, other, "config", "remote.origin.receivepack", "git-receive-pack")
	writeTestFile(t, filepath.Join(other, "c.go"), "package main\n")
	runTestGit(t, other, "add", "c.go")
	runTestGit(t, other, "commit", "-m", "feat: add c.go")
	runTestGit(t, other, "push", "origin", "main")

	if err := repo.Fetch(ctx, "origin"); err != nil {
		t.Fatalf("Fetch failed: %v", err)
	}
	ahead, behind, _, err = repo.AheadBehind(ctx, "origin", "main")
	if err != nil || ahead != 0 || behind != 1 {
		t.Fatalf("expected ahead=0 behind=1 after fetch, got %d %d (%v)", ahead, behind, err)
	}
	if err := repo.PullFFOnly(ctx, "origin", "main"); err != nil {
		t.Fatalf("PullFFOnly failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "c.go")); err != nil {
		t.Fatalf("expected c.go after fast-forward pull: %v", err)
	}
}
