package memory

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// NormalizeCanonicalPath converts a filesystem path to a canonical string key.
// On Windows, drive letters and path casing are normalized to lowercase and all
// separators are converted to forward slashes.
func NormalizeCanonicalPath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", fmt.Errorf("path must not be empty")
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path %q: %w", p, err)
	}
	cleaned := filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = filepath.Clean(resolved)
	}
	slashed := filepath.ToSlash(cleaned)
	if runtime.GOOS == "windows" {
		slashed = strings.ToLower(slashed)
	}
	return slashed, nil
}

// DiscoverRepository resolves the Git working tree containing dir using
// `git rev-parse --show-toplevel`. Separate worktrees return distinct
// CanonicalPaths; branch changes inside the same worktree preserve CanonicalPath.
// Commands outside Git repositories return ErrNotInGitRepo.
func DiscoverRepository(ctx context.Context, dir string) (*RepoIdentity, error) {
	targetDir := strings.TrimSpace(dir)
	if targetDir == "" {
		return nil, fmt.Errorf("%w: empty directory", ErrNotInGitRepo)
	}
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return nil, fmt.Errorf("resolve directory %q: %w", dir, err)
	}
	absDir = filepath.Clean(absDir)

	stdout, _, err := runGit(ctx, absDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotInGitRepo, absDir)
	}
	root := filepath.Clean(strings.TrimSpace(stdout))
	canonical, err := NormalizeCanonicalPath(root)
	if err != nil {
		return nil, fmt.Errorf("normalize repository root %q: %w", root, err)
	}

	id := &RepoIdentity{
		RootPath:      root,
		CanonicalPath: canonical,
		DisplayName:   filepath.Base(root),
	}

	// Best-effort branch and remote URL metadata; failures must not prevent repo identification.
	if branchOut, _, err := runGit(ctx, root, "symbolic-ref", "--short", "HEAD"); err == nil {
		id.Branch = strings.TrimSpace(branchOut)
	}
	if remoteOut, _, err := runGit(ctx, root, "config", "--get", "remote.origin.url"); err == nil {
		id.RemoteURL = strings.TrimSpace(remoteOut)
	}

	return id, nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}
