package memory

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
)

// GlobalCommandMatch pairs a matched command with its owning repository identity.
// Used only when the user explicitly opts into --all-repos search.
type GlobalCommandMatch struct {
	Command  Command `json:"command"`
	RepoName string  `json:"repo_name"`
	RepoRoot string  `json:"repo_root"`
}

// GlobalOverview summarizes RepoMemory usage across all tracked repositories.
type GlobalOverview struct {
	DBPath        string        `json:"db_path"`
	DBSizeBytes   int64         `json:"db_size_bytes"`
	TotalRepos    int           `json:"total_repos"`
	TotalCommands int           `json:"total_commands"`
	SuccessCount  int           `json:"success_count"`
	FailureCount  int           `json:"failure_count"`
	TopRepos      []RepoSummary `json:"top_repos"`
}

// SearchAllRepositories searches across every tracked repository.
// Callers must ONLY invoke this when the user explicitly passes --all-repos.
func (s *SQLiteStore) SearchAllRepositories(ctx context.Context, opts SearchOptions) ([]GlobalCommandMatch, error) {
	queryText := strings.TrimSpace(opts.Query)
	if queryText == "" {
		return nil, fmt.Errorf("search query must not be empty")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}

	repos, err := s.ListRepositories(ctx)
	if err != nil {
		return nil, err
	}

	var all []GlobalCommandMatch
	for _, r := range repos {
		cmds, err := s.SearchCommands(ctx, r.ID, SearchOptions{
			Query:           queryText,
			Limit:           limit,
			SuccessOnly:     opts.SuccessOnly,
			Branch:          opts.Branch,
			Rank:            opts.Rank,
			NaturalLanguage: opts.NaturalLanguage,
		})
		if err != nil {
			return nil, err
		}
		for _, c := range cmds {
			all = append(all, GlobalCommandMatch{
				Command:  c,
				RepoName: r.DisplayName,
				RepoRoot: r.RootPath,
			})
		}
	}

	sort.Slice(all, func(i, j int) bool {
		if !all[i].Command.Timestamp.Equal(all[j].Command.Timestamp) {
			return all[i].Command.Timestamp.After(all[j].Command.Timestamp)
		}
		return all[i].Command.ID > all[j].Command.ID
	})

	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// Overview computes global RepoMemory statistics across all tracked repositories.
func (s *SQLiteStore) Overview(ctx context.Context, topLimit int) (*GlobalOverview, error) {
	if topLimit <= 0 {
		topLimit = 5
	}

	summaries, err := s.ListRepositorySummaries(ctx)
	if err != nil {
		return nil, err
	}

	ov := &GlobalOverview{
		DBPath:     s.path,
		TotalRepos: len(summaries),
		TopRepos:   []RepoSummary{},
	}
	if info, statErr := os.Stat(s.path); statErr == nil {
		ov.DBSizeBytes = info.Size()
	}

	s.mu.Lock()
	err = s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN exit_code = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN exit_code <> 0 THEN 1 ELSE 0 END), 0)
		FROM commands
	`).Scan(&ov.TotalCommands, &ov.SuccessCount, &ov.FailureCount)
	s.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("compute global overview: %w", err)
	}

	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].CommandCount != summaries[j].CommandCount {
			return summaries[i].CommandCount > summaries[j].CommandCount
		}
		return summaries[i].Repository.LastSeen.After(summaries[j].Repository.LastSeen)
	})
	if len(summaries) > topLimit {
		summaries = summaries[:topLimit]
	}
	ov.TopRepos = summaries
	return ov, nil
}
