package memory

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// CheckIntegrity runs SQLite's `PRAGMA quick_check` and reports whether the database is healthy.
func (s *SQLiteStore) CheckIntegrity(ctx context.Context) (bool, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var result string
	if err := s.db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&result); err != nil {
		return false, "", fmt.Errorf("run PRAGMA quick_check: %w", err)
	}
	trimmed := strings.TrimSpace(result)
	return strings.EqualFold(trimmed, "ok"), trimmed, nil
}

// RebuildFTS rebuilds the optional commands_fts index from the commands table.
// It is a no-op when FTS5 is not active.
func (s *SQLiteStore) RebuildFTS(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.fts5 {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO commands_fts(commands_fts) VALUES('rebuild')`); err != nil {
		return fmt.Errorf("rebuild FTS5 index: %w", err)
	}
	return nil
}

// CompactResult reports the SQLite database file size before and after compaction.
type CompactResult struct {
	BeforeBytes int64 `json:"before_bytes"`
	AfterBytes  int64 `json:"after_bytes"`
}

// Compact checkpoints the WAL, runs VACUUM, and runs PRAGMA optimize to reclaim
// unused pages and refresh SQLite query planner statistics.
func (s *SQLiteStore) Compact(ctx context.Context) (*CompactResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var before int64
	if info, err := os.Stat(s.path); err == nil {
		before = info.Size()
	}

	for _, stmt := range []string{
		`PRAGMA wal_checkpoint(TRUNCATE)`,
		`VACUUM`,
		`PRAGMA optimize`,
	} {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return nil, fmt.Errorf("compact (%s): %w", stmt, err)
		}
	}

	var after int64
	if info, err := os.Stat(s.path); err == nil {
		after = info.Size()
	}

	return &CompactResult{
		BeforeBytes: before,
		AfterBytes:  after,
	}, nil
}

// RecoverCorruptDB moves a corrupt SQLite database file (plus any -wal/-shm sidecars)
// aside to `<dbPath>.corrupt.<timestamp>` so the original file is preserved for
// inspection while allowing RepoMemory to initialize a fresh database cleanly.
func RecoverCorruptDB(dbPath string) (string, error) {
	if strings.TrimSpace(dbPath) == "" {
		return "", fmt.Errorf("database path must not be empty")
	}
	if _, err := os.Stat(dbPath); err != nil {
		return "", fmt.Errorf("stat database %q: %w", dbPath, err)
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	backupPath := fmt.Sprintf("%s.corrupt.%s", dbPath, stamp)
	if err := os.Rename(dbPath, backupPath); err != nil {
		return "", fmt.Errorf("backup corrupt database: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		sidecar := dbPath + suffix
		if _, err := os.Stat(sidecar); err == nil {
			_ = os.Rename(sidecar, backupPath+suffix)
		}
	}
	return backupPath, nil
}
