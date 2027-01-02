package memory

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// DailyTrend summarizes command activity for a single calendar day in one repository.
type DailyTrend struct {
	Date           string `json:"date"`
	TotalCommands  int    `json:"total_commands"`
	SuccessCount   int    `json:"success_count"`
	FailureCount   int    `json:"failure_count"`
	UniqueCommands int    `json:"unique_commands"`
}

// RepositoryTrends returns daily command activity for repoID over the past days
// (default 14), ordered newest day first.
func (s *SQLiteStore) RepositoryTrends(ctx context.Context, repoID int64, days int) ([]DailyTrend, error) {
	if days <= 0 {
		days = 14
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339Nano)

	s.mu.Lock()
	rows, err := s.db.QueryContext(ctx, `
		SELECT command, exit_code, timestamp
		FROM commands
		WHERE repo_id = ? AND timestamp >= ?
		ORDER BY timestamp DESC
	`, repoID, cutoff)
	if err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("query repository trends: %w", err)
	}

	type bucket struct {
		trend  DailyTrend
		unique map[string]struct{}
	}
	byDay := make(map[string]*bucket)

	for rows.Next() {
		var cmd, tsStr string
		var ec int
		if err := rows.Scan(&cmd, &ec, &tsStr); err != nil {
			_ = rows.Close()
			s.mu.Unlock()
			return nil, fmt.Errorf("scan trend row: %w", err)
		}
		ts := parseTime(tsStr)
		if ts.IsZero() {
			continue
		}
		day := ts.Local().Format("2006-01-02")
		b, ok := byDay[day]
		if !ok {
			b = &bucket{
				trend:  DailyTrend{Date: day},
				unique: make(map[string]struct{}),
			}
			byDay[day] = b
		}
		b.trend.TotalCommands++
		if ec == 0 {
			b.trend.SuccessCount++
		} else {
			b.trend.FailureCount++
		}
		b.unique[cmd] = struct{}{}
	}
	_ = rows.Close()
	err = rows.Err()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	out := make([]DailyTrend, 0, len(byDay))
	for _, b := range byDay {
		b.trend.UniqueCommands = len(b.unique)
		out = append(out, b.trend)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Date > out[j].Date
	})
	return out, nil
}
