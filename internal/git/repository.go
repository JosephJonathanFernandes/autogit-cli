package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

var (
	// ErrNotARepository is returned when the target directory is not inside a Git repository.
	ErrNotARepository = errors.New("directory is not a Git repository")
	// ErrDetachedHEAD is returned when HEAD is detached and no branch is checked out.
	ErrDetachedHEAD = errors.New("HEAD is detached; checkout a branch or configure \"branch\" explicitly")
	// ErrProtectedBranch is returned when automated commits are blocked on a protected branch.
	ErrProtectedBranch = errors.New("current branch is protected; pausing automatic commit")
)

// IsProtectedBranch reports whether branch matches any exact name or glob pattern in patterns.
func IsProtectedBranch(branch string, patterns []string) bool {
	b := strings.TrimSpace(branch)
	if b == "" || len(patterns) == 0 {
		return false
	}
	for _, raw := range patterns {
		pat := strings.TrimSpace(raw)
		if pat == "" {
			continue
		}
		if b == pat {
			return true
		}
		if matched, err := path.Match(pat, b); err == nil && matched {
			return true
		}
	}
	return false
}

// Repository wraps Git CLI operations rooted at a repository top-level directory.
type Repository struct {
	Root    string
	WorkDir string
}

// FileChange represents a single entry from `git status --porcelain=v1 -z`.
type FileChange struct {
	Path           string
	OrigPath       string
	IndexStatus    byte
	WorkTreeStatus byte
}

// StatusResult categorizes working tree and index changes separately.
type StatusResult struct {
	Staged     []FileChange
	Unstaged   []FileChange
	Untracked  []FileChange
	Conflicted []FileChange
}

// HasStaged reports whether the Git index already contains staged changes.
func (s *StatusResult) HasStaged() bool {
	return len(s.Staged) > 0
}

// HasUnstagedOrUntracked reports whether there are unstaged modifications/deletions or untracked files.
func (s *StatusResult) HasUnstagedOrUntracked() bool {
	return len(s.Unstaged) > 0 || len(s.Untracked) > 0
}

// HasConflicts reports whether the working tree contains unmerged conflict entries.
func (s *StatusResult) HasConflicts() bool {
	return len(s.Conflicted) > 0
}

// IsClean reports whether there are no staged, unstaged, untracked, or conflicted files.
func (s *StatusResult) IsClean() bool {
	return !s.HasStaged() && !s.HasUnstagedOrUntracked() && !s.HasConflicts()
}

// CheckGitInstalled verifies that `git` is available on PATH and returns its version string.
func CheckGitInstalled(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git is not installed or not on PATH: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Open validates that dir is inside a Git repository and returns a Repository handle.
func Open(ctx context.Context, dir string) (*Repository, error) {
	if _, err := CheckGitInstalled(ctx); err != nil {
		return nil, err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve directory %q: %w", dir, err)
	}
	absDir = filepath.Clean(absDir)

	stdout, _, err := runGitInDir(ctx, absDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotARepository, absDir)
	}
	root := filepath.Clean(strings.TrimSpace(stdout))
	return &Repository{
		Root:    root,
		WorkDir: absDir,
	}, nil
}

// GitDir returns the absolute path to the repository's `.git` directory.
func (r *Repository) GitDir(ctx context.Context) (string, error) {
	stdout, _, err := r.run(ctx, "rev-parse", "--git-dir")
	if err != nil {
		return "", fmt.Errorf("determine git dir: %w", err)
	}
	d := strings.TrimSpace(stdout)
	if !filepath.IsAbs(d) {
		d = filepath.Join(r.Root, d)
	}
	return filepath.Clean(d), nil
}

// CurrentBranch returns the checked-out branch name, supporting unborn branches (0 commits).
func (r *Repository) CurrentBranch(ctx context.Context) (string, error) {
	stdout, stderr, err := r.run(ctx, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		if strings.Contains(stderr, "not a symbolic ref") || strings.Contains(stderr, "No such ref") {
			return "", ErrDetachedHEAD
		}
		return "", fmt.Errorf("detect current branch: %w (%s)", err, strings.TrimSpace(stderr))
	}
	branch := strings.TrimSpace(stdout)
	if branch == "" {
		return "", ErrDetachedHEAD
	}
	return branch, nil
}

// ConfigValue reads a Git configuration value using `git config --get <key>`.
// It returns an empty string and nil error if the key is not set.
func (r *Repository) ConfigValue(ctx context.Context, key string) (string, error) {
	stdout, stderr, err := r.run(ctx, "config", "--get", key)
	if err != nil {
		if strings.TrimSpace(stderr) == "" {
			return "", nil
		}
		return "", fmt.Errorf("git config --get %s: %w (%s)", key, err, strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(stdout), nil
}

// HasCommits reports whether HEAD points to at least one commit.
func (r *Repository) HasCommits(ctx context.Context) bool {
	_, _, err := r.run(ctx, "rev-parse", "--verify", "HEAD")
	return err == nil
}

// Remotes lists the names of all configured remotes.
func (r *Repository) Remotes(ctx context.Context) ([]string, error) {
	stdout, stderr, err := r.run(ctx, "remote")
	if err != nil {
		return nil, fmt.Errorf("list remotes: %w (%s)", err, strings.TrimSpace(stderr))
	}
	var remotes []string
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			remotes = append(remotes, line)
		}
	}
	return remotes, nil
}

// HasRemote reports whether the named remote is configured.
func (r *Repository) HasRemote(ctx context.Context, name string) (bool, error) {
	remotes, err := r.Remotes(ctx)
	if err != nil {
		return false, err
	}
	for _, rm := range remotes {
		if rm == name {
			return true, nil
		}
	}
	return false, nil
}

// Status parses `git status --porcelain=v1 -z --untracked-files=all` into categorized lists.
func (r *Repository) Status(ctx context.Context) (*StatusResult, error) {
	stdout, stderr, err := r.run(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, fmt.Errorf("git status: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return parsePorcelainStatus(stdout), nil
}

func parsePorcelainStatus(raw string) *StatusResult {
	res := &StatusResult{}
	if raw == "" {
		return res
	}
	entries := strings.Split(raw, "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		x := entry[0]
		y := entry[1]
		path := entry[3:]

		change := FileChange{
			Path:           filepath.ToSlash(path),
			IndexStatus:    x,
			WorkTreeStatus: y,
		}

		// With -z, rename/copy entries are followed by the original path as the next NUL token.
		if (x == 'R' || x == 'C') && i+1 < len(entries) {
			i++
			change.OrigPath = filepath.ToSlash(entries[i])
		}

		if x == '?' && y == '?' {
			res.Untracked = append(res.Untracked, change)
			continue
		}
		if x == '!' && y == '!' {
			continue
		}
		if isConflictCode(x, y) {
			res.Conflicted = append(res.Conflicted, change)
			continue
		}
		if x != ' ' {
			res.Staged = append(res.Staged, change)
		}
		if y != ' ' {
			res.Unstaged = append(res.Unstaged, change)
		}
	}
	return res
}

func isConflictCode(x, y byte) bool {
	if x == 'U' || y == 'U' {
		return true
	}
	return (x == 'A' && y == 'A') || (x == 'D' && y == 'D')
}

func (r *Repository) run(ctx context.Context, args ...string) (string, string, error) {
	return runGitInDir(ctx, r.Root, args...)
}

func runGitInDir(ctx context.Context, dir string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}
