package memory

import (
	"context"
	"fmt"
	"os"
)

// OrphanRepo represents a tracked repository whose root_path no longer exists on disk.
type OrphanRepo struct {
	Repository   Repository `json:"repository"`
	CommandCount int        `json:"command_count"`
}

// FindOrphanRepositories returns tracked repositories whose RootPath is missing on disk.
func (s *SQLiteStore) FindOrphanRepositories(ctx context.Context) ([]OrphanRepo, error) {
	summaries, err := s.ListRepositorySummaries(ctx)
	if err != nil {
		return nil, err
	}
	var orphans []OrphanRepo
	for _, sum := range summaries {
		if _, statErr := os.Stat(sum.Repository.RootPath); os.IsNotExist(statErr) {
			orphans = append(orphans, OrphanRepo{
				Repository:   sum.Repository,
				CommandCount: sum.CommandCount,
			})
		}
	}
	return orphans, nil
}

// DeleteRepositoryByID deletes a repository record and cascades to its commands,
// sessions, pins, and workflows. Returns the number of rows deleted from repositories.
func (s *SQLiteStore) DeleteRepositoryByID(ctx context.Context, repoID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.ExecContext(ctx, `DELETE FROM repositories WHERE id = ?`, repoID)
	if err != nil {
		return 0, fmt.Errorf("delete repository %d: %w", repoID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read deleted repository count: %w", err)
	}
	if affected == 0 {
		return 0, fmt.Errorf("%w: repository %d", ErrNotFound, repoID)
	}
	return affected, nil
}
