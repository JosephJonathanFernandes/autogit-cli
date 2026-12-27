package memory

import (
	"context"
	"fmt"
	"time"
)

// PruneOlderThan deletes commands older than maxAgeDays (strictly scoped to repoID
// when repoID > 0, or across all repositories when repoID == 0) and removes any
// sessions left with zero commands.
func (s *SQLiteStore) PruneOlderThan(ctx context.Context, maxAgeDays int, repoID int64) (int64, error) {
	if maxAgeDays < 1 {
		return 0, fmt.Errorf("maxAgeDays must be >= 1, got %d", maxAgeDays)
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -maxAgeDays).Format(time.RFC3339Nano)

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin prune tx: %w", err)
	}

	var res interface{ RowsAffected() (int64, error) }
	if repoID > 0 {
		res, err = tx.ExecContext(ctx, `DELETE FROM commands WHERE repo_id = ? AND timestamp < ?`, repoID, cutoff)
	} else {
		res, err = tx.ExecContext(ctx, `DELETE FROM commands WHERE timestamp < ?`, cutoff)
	}
	if err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("prune old commands: %w", err)
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("read pruned count: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM sessions
		WHERE id NOT IN (SELECT DISTINCT session_id FROM commands WHERE session_id <> '')
	`); err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("clean orphaned sessions: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit prune tx: %w", err)
	}
	return deleted, nil
}
