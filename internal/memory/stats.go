package memory

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// TopCommand summarizes frequency and outcome metrics for one command string in a repository.
type TopCommand struct {
	Command       string
	Count         int
	SuccessCount  int
	FailureCount  int
	LastUsed      time.Time
	AvgDurationMS int64
}

// BranchStat summarizes command count per branch inside a repository.
type BranchStat struct {
	Branch string
	Count  int
}

// RepoStats summarizes command history metrics strictly for a single repository.
type RepoStats struct {
	Repository     Repository
	TotalCommands  int
	SuccessCount   int
	FailureCount   int
	UniqueCommands int
	SessionCount   int
	FirstCommandAt time.Time
	LastCommandAt  time.Time
	TopBranches    []BranchStat
}

// RepoSummary pairs a tracked repository with its stored command count.
type RepoSummary struct {
	Repository   Repository
	CommandCount int
}

// TopCommands returns the most frequently executed commands strictly scoped to repoID.
func (s *SQLiteStore) TopCommands(ctx context.Context, repoID int64, opts ListOptions) ([]TopCommand, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}

	clauses := []string{"repo_id = ?"}
	args := []any{repoID}
	if opts.SuccessOnly {
		clauses = append(clauses, "exit_code = 0")
	}
	if b := strings.TrimSpace(opts.Branch); b != "" {
		clauses = append(clauses, "branch = ?")
		args = append(args, b)
	}
	if !opts.Since.IsZero() {
		clauses = append(clauses, "timestamp >= ?")
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}
	args = append(args, limit)

	query := fmt.Sprintf(`
		SELECT
			command,
			COUNT(*) AS cnt,
			SUM(CASE WHEN exit_code = 0 THEN 1 ELSE 0 END) AS ok_cnt,
			SUM(CASE WHEN exit_code <> 0 THEN 1 ELSE 0 END) AS fail_cnt,
			MAX(timestamp) AS last_used,
			CAST(AVG(duration_ms) AS INTEGER) AS avg_dur
		FROM commands
		WHERE %s
		GROUP BY command
		ORDER BY cnt DESC, last_used DESC
		LIMIT ?
	`, strings.Join(clauses, " AND "))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query top commands: %w", err)
	}
	defer rows.Close()

	var out []TopCommand
	for rows.Next() {
		var tc TopCommand
		var lastStr string
		if err := rows.Scan(&tc.Command, &tc.Count, &tc.SuccessCount, &tc.FailureCount, &lastStr, &tc.AvgDurationMS); err != nil {
			return nil, fmt.Errorf("scan top command: %w", err)
		}
		tc.LastUsed = parseTime(lastStr)
		out = append(out, tc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate top commands: %w", err)
	}
	return out, nil
}

// RepositoryStats computes aggregate statistics strictly for repoID.
func (s *SQLiteStore) RepositoryStats(ctx context.Context, repoID int64) (*RepoStats, error) {
	repo, err := s.GetRepositoryByID(ctx, repoID)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	stats := &RepoStats{Repository: *repo}

	var firstStr, lastStr string
	if err := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN exit_code = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN exit_code <> 0 THEN 1 ELSE 0 END), 0),
			COUNT(DISTINCT command),
			COALESCE(MIN(timestamp), ''),
			COALESCE(MAX(timestamp), '')
		FROM commands
		WHERE repo_id = ?
	`, repoID).Scan(
		&stats.TotalCommands,
		&stats.SuccessCount,
		&stats.FailureCount,
		&stats.UniqueCommands,
		&firstStr,
		&lastStr,
	); err != nil {
		return nil, fmt.Errorf("compute repository stats: %w", err)
	}
	stats.FirstCommandAt = parseTime(firstStr)
	stats.LastCommandAt = parseTime(lastStr)

	// Count distinct non-empty sessions recorded in commands for this repo so
	// switching repos within the same terminal session stays accurate.
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT session_id) FROM commands WHERE repo_id = ? AND session_id <> ''
	`, repoID).Scan(&stats.SessionCount); err != nil {
		return nil, fmt.Errorf("count repository sessions: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT CASE WHEN branch = '' THEN '(unknown)' ELSE branch END AS b, COUNT(*) AS cnt
		FROM commands
		WHERE repo_id = ?
		GROUP BY b
		ORDER BY cnt DESC, b ASC
		LIMIT 5
	`, repoID)
	if err != nil {
		return nil, fmt.Errorf("query top branches: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var bs BranchStat
		if err := rows.Scan(&bs.Branch, &bs.Count); err != nil {
			return nil, fmt.Errorf("scan branch stat: %w", err)
		}
		stats.TopBranches = append(stats.TopBranches, bs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate branch stats: %w", err)
	}

	return stats, nil
}

// ListRepositorySummaries returns all tracked repositories paired with their command counts.
func (s *SQLiteStore) ListRepositorySummaries(ctx context.Context) ([]RepoSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, `
		SELECT
			r.id, r.root_path, r.canonical_path, r.display_name, r.remote_url, r.first_seen, r.last_seen,
			COUNT(c.id) AS cmd_count
		FROM repositories r
		LEFT JOIN commands c ON c.repo_id = r.id
		GROUP BY r.id
		ORDER BY r.last_seen DESC, r.id DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list repository summaries: %w", err)
	}
	defer rows.Close()

	var out []RepoSummary
	for rows.Next() {
		var rs RepoSummary
		var firstStr, lastStr string
		if err := rows.Scan(
			&rs.Repository.ID,
			&rs.Repository.RootPath,
			&rs.Repository.CanonicalPath,
			&rs.Repository.DisplayName,
			&rs.Repository.RemoteURL,
			&firstStr,
			&lastStr,
			&rs.CommandCount,
		); err != nil {
			return nil, fmt.Errorf("scan repository summary: %w", err)
		}
		rs.Repository.FirstSeen = parseTime(firstStr)
		rs.Repository.LastSeen = parseTime(lastStr)
		out = append(out, rs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repository summaries: %w", err)
	}
	return out, nil
}

// ClearRepositoryCommands deletes all stored commands and sessions strictly for repoID
// inside a single transaction. Existing commands_fts triggers stay synchronized automatically.
func (s *SQLiteStore) ClearRepositoryCommands(ctx context.Context, repoID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin clear repository tx: %w", err)
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM commands WHERE repo_id = ?`, repoID)
	if err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("delete commands for repo %d: %w", repoID, err)
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("read deleted command count: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE repo_id = ?`, repoID); err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("delete sessions for repo %d: %w", repoID, err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit clear repository tx: %w", err)
	}
	return deleted, nil
}

// BranchSummary summarizes command activity per branch inside a single repository.
type BranchSummary struct {
	Branch        string    `json:"branch"`
	CommandCount  int       `json:"command_count"`
	SuccessCount  int       `json:"success_count"`
	FailureCount  int       `json:"failure_count"`
	LastCommandAt time.Time `json:"last_command_at"`
}

// ListBranchSummaries returns all branches seen in repoID's command history, ordered by most recent activity.
func (s *SQLiteStore) ListBranchSummaries(ctx context.Context, repoID int64) ([]BranchSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, `
		SELECT
			CASE WHEN branch = '' THEN '(unknown)' ELSE branch END AS b,
			COUNT(*) AS cnt,
			SUM(CASE WHEN exit_code = 0 THEN 1 ELSE 0 END) AS ok_cnt,
			SUM(CASE WHEN exit_code <> 0 THEN 1 ELSE 0 END) AS fail_cnt,
			MAX(timestamp) AS last_ts
		FROM commands
		WHERE repo_id = ?
		GROUP BY b
		ORDER BY last_ts DESC, cnt DESC
	`, repoID)
	if err != nil {
		return nil, fmt.Errorf("list branch summaries: %w", err)
	}
	defer rows.Close()

	var out []BranchSummary
	for rows.Next() {
		var bs BranchSummary
		var lastStr string
		if err := rows.Scan(&bs.Branch, &bs.CommandCount, &bs.SuccessCount, &bs.FailureCount, &lastStr); err != nil {
			return nil, fmt.Errorf("scan branch summary: %w", err)
		}
		bs.LastCommandAt = parseTime(lastStr)
		out = append(out, bs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate branch summaries: %w", err)
	}
	return out, nil
}
