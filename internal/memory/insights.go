package memory

import (
	"context"
	"fmt"
)

// CommandDurationStat summarizes execution duration for a command inside one repository.
type CommandDurationStat struct {
	Command       string `json:"command"`
	Count         int    `json:"count"`
	AvgDurationMS int64  `json:"avg_duration_ms"`
	MaxDurationMS int64  `json:"max_duration_ms"`
}

// CommandFailureStat summarizes failure hotspots for a command inside one repository.
type CommandFailureStat struct {
	Command     string  `json:"command"`
	Total       int     `json:"total"`
	Failures    int     `json:"failures"`
	FailureRate float64 `json:"failure_rate"`
}

// RepoInsights aggregates read-only operational insights strictly for a single repository.
type RepoInsights struct {
	Repository      Repository            `json:"repository"`
	SlowestCommands []CommandDurationStat `json:"slowest_commands"`
	FailingCommands []CommandFailureStat  `json:"failing_commands"`
	ActiveHours     [24]int               `json:"active_hours"`
}

// RepositoryInsights computes slowest commands, failure hotspots, and hourly activity
// distribution strictly scoped to repoID.
func (s *SQLiteStore) RepositoryInsights(ctx context.Context, repoID int64, limit int) (*RepoInsights, error) {
	if limit <= 0 {
		limit = 10
	}
	repo, err := s.GetRepositoryByID(ctx, repoID)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	out := &RepoInsights{
		Repository:      *repo,
		SlowestCommands: []CommandDurationStat{},
		FailingCommands: []CommandFailureStat{},
	}

	// 1. Slowest commands (only commands with measured duration_ms > 0).
	slowRows, err := s.db.QueryContext(ctx, `
		SELECT
			command,
			COUNT(*) AS cnt,
			CAST(AVG(duration_ms) AS INTEGER) AS avg_ms,
			MAX(duration_ms) AS max_ms
		FROM commands
		WHERE repo_id = ? AND duration_ms > 0
		GROUP BY command
		ORDER BY avg_ms DESC, cnt DESC
		LIMIT ?
	`, repoID, limit)
	if err != nil {
		return nil, fmt.Errorf("query slowest commands: %w", err)
	}
	for slowRows.Next() {
		var item CommandDurationStat
		if err := slowRows.Scan(&item.Command, &item.Count, &item.AvgDurationMS, &item.MaxDurationMS); err != nil {
			_ = slowRows.Close()
			return nil, fmt.Errorf("scan slowest command: %w", err)
		}
		out.SlowestCommands = append(out.SlowestCommands, item)
	}
	if err := slowRows.Close(); err != nil {
		return nil, err
	}
	if err := slowRows.Err(); err != nil {
		return nil, err
	}

	// 2. Failure hotspots (commands with at least one non-zero exit code).
	failRows, err := s.db.QueryContext(ctx, `
		SELECT
			command,
			COUNT(*) AS total,
			SUM(CASE WHEN exit_code <> 0 THEN 1 ELSE 0 END) AS fail_cnt
		FROM commands
		WHERE repo_id = ?
		GROUP BY command
		HAVING fail_cnt > 0
		ORDER BY fail_cnt DESC, (CAST(fail_cnt AS REAL) / COUNT(*)) DESC
		LIMIT ?
	`, repoID, limit)
	if err != nil {
		return nil, fmt.Errorf("query failing commands: %w", err)
	}
	for failRows.Next() {
		var item CommandFailureStat
		if err := failRows.Scan(&item.Command, &item.Total, &item.Failures); err != nil {
			_ = failRows.Close()
			return nil, fmt.Errorf("scan failing command: %w", err)
		}
		if item.Total > 0 {
			item.FailureRate = float64(item.Failures) / float64(item.Total)
		}
		out.FailingCommands = append(out.FailingCommands, item)
	}
	if err := failRows.Close(); err != nil {
		return nil, err
	}
	if err := failRows.Err(); err != nil {
		return nil, err
	}

	// 3. Active local-time hour distribution.
	tsRows, err := s.db.QueryContext(ctx, `SELECT timestamp FROM commands WHERE repo_id = ?`, repoID)
	if err != nil {
		return nil, fmt.Errorf("query command timestamps: %w", err)
	}
	for tsRows.Next() {
		var raw string
		if err := tsRows.Scan(&raw); err != nil {
			_ = tsRows.Close()
			return nil, fmt.Errorf("scan command timestamp: %w", err)
		}
		if parsed := parseTime(raw); !parsed.IsZero() {
			out.ActiveHours[parsed.Local().Hour()]++
		}
	}
	if err := tsRows.Close(); err != nil {
		return nil, err
	}
	if err := tsRows.Err(); err != nil {
		return nil, err
	}

	return out, nil
}
