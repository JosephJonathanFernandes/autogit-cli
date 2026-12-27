package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const stageBatchSize = 50

var (
	// ErrUserStagedChanges indicates the index already has staged changes not created by AutoGit.
	ErrUserStagedChanges = errors.New("index already contains user-staged changes; pausing automatic commit")
	// ErrMergeConflicts indicates unresolved merge conflicts exist in the repository.
	ErrMergeConflicts = errors.New("repository has unresolved merge conflicts; pausing automatic commit")
)

var defaultTempPatterns = []string{
	"*.tmp",
	"*.temp",
	"*.swp",
	"*.swo",
	"*~",
	".#*",
	"*.part",
	"*.crdownload",
	"~*",
}

// StageOptions configures safe staging behavior.
type StageOptions struct {
	WatchPaths        []string
	IgnorePatterns    []string
	SensitivePatterns []string
	MaxFileSizeBytes  int64
}

// StageResult reports what AutoGit staged (or would stage in a dry run) and what it deliberately skipped.
type StageResult struct {
	Staged           []string
	SkippedSensitive []string
	SkippedIgnored   []string
	SkippedOutside   []string
	SkippedLarge     []string
	Changes          map[string]FileChange
}

// IsSensitive checks whether relPath matches any configured sensitive file pattern.
// Matching is case-insensitive against both the base filename and the slash-normalized path.
func IsSensitive(relPath string, patterns []string) bool {
	norm := strings.ToLower(strings.TrimPrefix(filepath.ToSlash(relPath), "./"))
	base := path.Base(norm)

	for _, raw := range patterns {
		pat := strings.ToLower(strings.TrimSpace(filepath.ToSlash(raw)))
		if pat == "" {
			continue
		}
		if matched, _ := path.Match(pat, base); matched {
			return true
		}
		if matched, _ := path.Match(pat, norm); matched {
			return true
		}
		// Match prefix patterns like ".env.*" on nested paths as well.
		for _, seg := range strings.Split(norm, "/") {
			if matched, _ := path.Match(pat, seg); matched {
				return true
			}
		}
	}
	return false
}

// IsIgnored checks whether relPath matches ignorePatterns or built-in temporary file patterns.
func IsIgnored(relPath string, ignorePatterns []string) bool {
	norm := strings.TrimPrefix(filepath.ToSlash(relPath), "./")
	norm = strings.TrimSuffix(norm, "/")
	if norm == "" || norm == "." {
		return false
	}
	base := path.Base(norm)
	lowerBase := strings.ToLower(base)
	lowerNorm := strings.ToLower(norm)
	segs := strings.Split(lowerNorm, "/")

	// Always ignore .git internals.
	for _, seg := range segs {
		if seg == ".git" {
			return true
		}
	}

	// Ignore common temporary/swap files.
	for _, tp := range defaultTempPatterns {
		if matched, _ := path.Match(strings.ToLower(tp), lowerBase); matched {
			return true
		}
	}

	for _, raw := range ignorePatterns {
		pat := strings.TrimSpace(filepath.ToSlash(raw))
		pat = strings.TrimPrefix(pat, "./")
		pat = strings.TrimSuffix(pat, "/")
		if pat == "" {
			continue
		}
		lowerPat := strings.ToLower(pat)

		// Segment match for directory/file names like "node_modules", "dist", ".git".
		if !strings.Contains(lowerPat, "/") {
			for _, seg := range segs {
				if seg == lowerPat {
					return true
				}
				if matched, _ := path.Match(lowerPat, seg); matched {
					return true
				}
			}
		} else {
			if lowerNorm == lowerPat || strings.HasPrefix(lowerNorm, lowerPat+"/") {
				return true
			}
			if matched, _ := path.Match(lowerPat, lowerNorm); matched {
				return true
			}
		}
	}
	return false
}

// PreviewEligible inspects repository status and calculates which paths would be staged
// without modifying the Git index or working tree.
func (r *Repository) PreviewEligible(ctx context.Context, opts StageOptions) (*StageResult, []string, error) {
	status, err := r.Status(ctx)
	if err != nil {
		return nil, nil, err
	}
	if status.HasStaged() {
		return nil, nil, ErrUserStagedChanges
	}
	if status.HasConflicts() {
		return nil, nil, ErrMergeConflicts
	}

	watchAbs, err := r.resolveWatchPaths(opts.WatchPaths)
	if err != nil {
		return nil, nil, err
	}

	res := &StageResult{
		Changes: make(map[string]FileChange),
	}
	candidates := make([]string, 0, len(status.Unstaged)+len(status.Untracked))
	seen := make(map[string]struct{})

	collect := func(changes []FileChange) {
		for _, ch := range changes {
			p := filepath.ToSlash(ch.Path)
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}

			absPath := filepath.Clean(filepath.Join(r.Root, filepath.FromSlash(p)))
			if !isWithinAny(absPath, r.WorkDir, watchAbs) {
				res.SkippedOutside = append(res.SkippedOutside, p)
				continue
			}

			if IsIgnored(p, opts.IgnorePatterns) {
				res.SkippedIgnored = append(res.SkippedIgnored, p)
				continue
			}
			if IsSensitive(p, opts.SensitivePatterns) {
				res.SkippedSensitive = append(res.SkippedSensitive, p)
				continue
			}
			if opts.MaxFileSizeBytes > 0 {
				if info, statErr := os.Stat(absPath); statErr == nil && !info.IsDir() && info.Size() > opts.MaxFileSizeBytes {
					res.SkippedLarge = append(res.SkippedLarge, p)
					continue
				}
			}
			candidates = append(candidates, p)
			res.Changes[p] = ch
		}
	}

	collect(status.Unstaged)
	collect(status.Untracked)
	sort.Strings(candidates)
	return res, candidates, nil
}

// StageEligible inspects repository status and stages ONLY eligible unstaged/untracked paths.
// It refuses to run if user-staged changes or merge conflicts are already present.
// It never runs `git add .` or `git add -A`.
func (r *Repository) StageEligible(ctx context.Context, opts StageOptions) (*StageResult, error) {
	res, candidates, err := r.PreviewEligible(ctx, opts)
	if err != nil {
		return nil, err
	}

	for i := 0; i < len(candidates); i += stageBatchSize {
		end := i + stageBatchSize
		if end > len(candidates) {
			end = len(candidates)
		}
		batch := candidates[i:end]
		args := make([]string, 0, len(batch)+2)
		args = append(args, "add", "--")
		args = append(args, batch...)
		if _, stderr, err := r.run(ctx, args...); err != nil {
			return res, fmt.Errorf("git add failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
		res.Staged = append(res.Staged, batch...)
	}

	return res, nil
}

// UnstageFiles removes only the specified paths from the Git index without modifying working tree files.
// This is used to safely roll back AutoGit's own staging when a user declines confirmation.
func (r *Repository) UnstageFiles(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	hasCommits := r.HasCommits(ctx)
	for i := 0; i < len(paths); i += stageBatchSize {
		end := i + stageBatchSize
		if end > len(paths) {
			end = len(paths)
		}
		batch := paths[i:end]
		var args []string
		if hasCommits {
			args = append([]string{"reset", "HEAD", "--"}, batch...)
		} else {
			args = append([]string{"rm", "--cached", "--quiet", "--"}, batch...)
		}
		if _, stderr, err := r.run(ctx, args...); err != nil {
			return fmt.Errorf("unstage files failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
	}
	return nil
}

func (r *Repository) resolveWatchPaths(watchPaths []string) ([]string, error) {
	if len(watchPaths) == 0 {
		return []string{r.WorkDir}, nil
	}
	absList := make([]string, 0, len(watchPaths))
	for _, w := range watchPaths {
		abs := filepath.Clean(filepath.Join(r.Root, w))
		if r.WorkDir != "" && r.WorkDir != r.Root {
			abs = filepath.Clean(filepath.Join(r.WorkDir, w))
		}
		if !isSubpathOrEqual(abs, r.Root) {
			return nil, fmt.Errorf("watch path %q escapes repository root", w)
		}
		absList = append(absList, abs)
	}
	return absList, nil
}

func isWithinAny(target, workDir string, watchPaths []string) bool {
	if workDir != "" && !isSubpathOrEqual(target, workDir) {
		return false
	}
	for _, wp := range watchPaths {
		if isSubpathOrEqual(target, wp) {
			return true
		}
	}
	return false
}

func isSubpathOrEqual(target, base string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	rel = filepath.Clean(rel)
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
