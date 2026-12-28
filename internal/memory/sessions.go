package memory

import (
	"context"
	"fmt"
	"time"
)

// SessionSummary summarizes command activity for one terminal session inside a repository.
type SessionSummary struct {
	SessionID      string    `json:"session_id"`
	Shell          string    `json:"shell,omitempty"`
	CommandCount   int       `json:"command_count"`
	SuccessCount   int       `json:"success_count"`
	FailureCount   int       `json:"failure_count"`
	FirstCommandAt time.Time `json:"first_command_at"`
	LastCommandAt  time.Time `json:"last_command_at"`
}

// ListSessions returns terminal sessions with commands strictly inside repoID,
// ordered by most recent command. Aggregating from commands ensures accuracy
// when a single terminal session visits multiple repositories.
func (s *SQLiteStore) ListSessions(ctx context.Context, repoID int64, limit int) ([]SessionSummary, error) {
	if limit <= 0 {
		limit = 20
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, `
		SELECT
			c.session_id,
			COALESCE(s.shell, '') AS shell,
			COUNT(*) AS cmd_count,
			SUM(CASE WHEN c.exit_code = 0 THEN 1 ELSE 0 END) AS ok_count,
			SUM(CASE WHEN c.exit_code <> 0 THEN 1 ELSE 0 END) AS fail_count,
			MIN(c.timestamp) AS first_ts,
			MAX(c.timestamp) AS last_ts
		FROM commands c
		LEFT JOIN sessions s ON s.id = c.session_id
		WHERE c.repo_id = ? AND c.session_id <> ''
		GROUP BY c.session_id
		ORDER BY last_ts DESC
		LIMIT ?
	`, repoID, limit)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	var out []SessionSummary
	for rows.Next() {
		var ss SessionSummary
		var firstStr, lastStr string
		if err := rows.Scan(&ss.SessionID, &ss.Shell, &ss.CommandCount, &ss.SuccessCount, &ss.FailureCount, &firstStr, &lastStr); err != nil {
			return nil, fmt.Errorf("scan session summary: %w", err)
		}
		ss.FirstCommandAt = parseTime(firstStr)
		ss.LastCommandAt = parseTime(lastStr)
		out = append(out, ss)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session summaries: %w", err)
	}
	return out, nil
}
