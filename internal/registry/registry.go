package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"autogit/internal/config"
	"autogit/internal/git"
	"autogit/internal/logger"
	"autogit/internal/runner"
)

// Registry persists the list of repository paths tracked by AutoGit's dashboard.
type Registry struct {
	Repos []string `json:"repos"`
}

// RepoStatus summarizes live health and Git status for a registered repository.
type RepoStatus struct {
	Path       string
	Name       string
	Valid      bool
	Branch     string
	Running    bool
	Paused     bool
	PID        int
	Staged     int
	Unstaged   int
	Untracked  int
	Conflicted int
	ConfigOK   bool
	LastLog    string
	Error      string
}

// DefaultStorePath returns AUTOGIT_HOME/repos.json if AUTOGIT_HOME is set,
// otherwise ~/.autogit/repos.json.
func DefaultStorePath() (string, error) {
	if home := strings.TrimSpace(os.Getenv("AUTOGIT_HOME")); home != "" {
		return filepath.Join(home, "repos.json"), nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	return filepath.Join(userHome, ".autogit", "repos.json"), nil
}

// Load reads the registry from path. Missing files return an empty Registry.
func Load(path string) (*Registry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Registry{}, nil
		}
		return nil, fmt.Errorf("read registry %q: %w", path, err)
	}
	var reg Registry
	if err := json.Unmarshal(data, &reg); err != nil {
		return nil, fmt.Errorf("parse registry %q: %w", path, err)
	}
	reg.Repos = normalizeList(reg.Repos)
	return &reg, nil
}

// Save writes the deduplicated registry to path.
func (r *Registry) Save(path string) error {
	r.Repos = normalizeList(r.Repos)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create registry directory: %w", err)
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal registry: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write registry %q: %w", path, err)
	}
	return nil
}

// Add registers a normalized absolute repository path, returning true if newly added.
func (r *Registry) Add(repoPath string) (bool, error) {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return false, fmt.Errorf("resolve path %q: %w", repoPath, err)
	}
	abs = filepath.Clean(abs)
	key := pathKey(abs)
	for _, existing := range r.Repos {
		if pathKey(existing) == key {
			return false, nil
		}
	}
	r.Repos = append(r.Repos, abs)
	return true, nil
}

// Remove deletes a repository path from the registry, returning true if removed.
func (r *Registry) Remove(repoPath string) (bool, error) {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return false, fmt.Errorf("resolve path %q: %w", repoPath, err)
	}
	key := pathKey(filepath.Clean(abs))
	filtered := make([]string, 0, len(r.Repos))
	removed := false
	for _, existing := range r.Repos {
		if pathKey(existing) == key {
			removed = true
			continue
		}
		filtered = append(filtered, existing)
	}
	r.Repos = filtered
	return removed, nil
}

// List returns a copy of the registered repository paths.
func (r *Registry) List() []string {
	out := make([]string, len(r.Repos))
	copy(out, r.Repos)
	return out
}

// InspectAll queries each registered repository and returns its live status summary.
func InspectAll(ctx context.Context, repos []string) []RepoStatus {
	results := make([]RepoStatus, 0, len(repos))
	for _, p := range repos {
		rs := RepoStatus{
			Path: p,
			Name: filepath.Base(p),
		}
		repo, err := git.Open(ctx, p)
		if err != nil {
			rs.Error = err.Error()
			results = append(results, rs)
			continue
		}
		rs.Valid = true
		rs.Path = repo.Root
		rs.Name = filepath.Base(repo.Root)

		if branch, err := repo.CurrentBranch(ctx); err == nil {
			rs.Branch = branch
		} else {
			rs.Branch = "(detached)"
		}

		if st, err := repo.Status(ctx); err == nil {
			rs.Staged = len(st.Staged)
			rs.Unstaged = len(st.Unstaged)
			rs.Untracked = len(st.Untracked)
			rs.Conflicted = len(st.Conflicted)
		} else {
			rs.Error = err.Error()
		}

		cfgPath := filepath.Join(repo.Root, config.DefaultFileName)
		if _, err := config.Load(cfgPath); err == nil {
			rs.ConfigOK = true
		}

		if gitDir, err := repo.GitDir(ctx); err == nil {
			pid, alive := runner.ReadRunningPID(gitDir)
			rs.PID = pid
			rs.Running = alive
			_, rs.Paused = runner.ReadPauseState(gitDir)
			if lines, err := logger.ReadRecent(runner.LogFilePath(gitDir), 1); err == nil && len(lines) > 0 {
				rs.LastLog = lines[0]
			}
		}

		results = append(results, rs)
	}
	return results
}

func normalizeList(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, p := range in {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		cleaned := filepath.Clean(trimmed)
		key := pathKey(cleaned)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

func pathKey(p string) string {
	return strings.ToLower(filepath.ToSlash(filepath.Clean(p)))
}
