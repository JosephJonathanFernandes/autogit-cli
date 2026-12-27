package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Ingest validates, resolves repository identity, suppresses duplicate captures,
// and persists a single command execution inside one SQLite transaction.
func Ingest(ctx context.Context, store *SQLiteStore, input IngestInput) (*IngestResult, error) {
	if store == nil {
		return nil, fmt.Errorf("store must not be nil")
	}

	// Preserve internal newlines for multiline commands; only strip outer CR/LF and whitespace.
	rawCmd := strings.TrimSpace(input.Command)
	if rawCmd == "" {
		return nil, ErrEmptyCommand
	}

	privacyOpts := input.Privacy
	if privacyOpts.MaxCommandLength == 0 && input.MaxCommandLength > 0 {
		privacyOpts.MaxCommandLength = input.MaxCommandLength
	}
	sanitized := SanitizeCommand(rawCmd, privacyOpts)
	if sanitized.Excluded {
		return &IngestResult{
			Excluded: true,
			Reason:   sanitized.Reason,
		}, nil
	}
	rawCmd = sanitized.Command
	truncated := sanitized.Truncated

	identity, err := DiscoverRepository(ctx, input.Cwd)
	if err != nil {
		return nil, err
	}

	branch := strings.TrimSpace(input.Branch)
	if branch == "" {
		branch = identity.Branch
	}
	cwdClean := filepath.Clean(input.Cwd)
	if abs, err := filepath.Abs(cwdClean); err == nil {
		cwdClean = filepath.Clean(abs)
	}
	ts := input.Timestamp.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin ingest tx: %w", err)
	}

	repo, err := upsertRepositoryTx(ctx, tx, *identity, ts)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	sessionID := strings.TrimSpace(input.SessionID)
	if sessionID != "" {
		if _, err := upsertSessionTx(ctx, tx, Session{
			ID:           sessionID,
			RepoID:       repo.ID,
			Shell:        strings.TrimSpace(input.Shell),
			StartedAt:    ts,
			LastActivity: ts,
		}); err != nil {
			_ = tx.Rollback()
			return nil, err
		}

		// Suppress duplicate captures for identical session/command/cwd/exit_code within the dedup window.
		dup, err := isDuplicateCommandTx(ctx, tx, repo.ID, sessionID, rawCmd, cwdClean, input.ExitCode, ts)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if dup {
			if err := tx.Commit(); err != nil {
				return nil, fmt.Errorf("commit duplicate ingest tx: %w", err)
			}
			return &IngestResult{
				Repository: repo,
				Duplicate:  true,
				Truncated:  truncated,
				Redacted:   sanitized.Redacted,
			}, nil
		}
	}

	cmd, err := insertCommandTx(ctx, tx, Command{
		RepoID:     repo.ID,
		Command:    rawCmd,
		Cwd:        cwdClean,
		Branch:     branch,
		ExitCode:   input.ExitCode,
		Timestamp:  ts,
		SessionID:  sessionID,
		DurationMS: input.DurationMS,
		Source:     strings.TrimSpace(input.Source),
	})
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit ingest tx: %w", err)
	}

	return &IngestResult{
		Repository: repo,
		Command:    cmd,
		Truncated:  truncated,
		Redacted:   sanitized.Redacted,
	}, nil
}

func isDuplicateCommandTx(ctx context.Context, tx *sql.Tx, repoID int64, sessionID, command, cwd string, exitCode int, ts time.Time) (bool, error) {
	var lastTS string
	err := tx.QueryRowContext(ctx, `
		SELECT timestamp
		FROM commands
		WHERE repo_id = ? AND session_id = ? AND command = ? AND cwd = ? AND exit_code = ?
		ORDER BY timestamp DESC, id DESC
		LIMIT 1
	`, repoID, sessionID, command, cwd, exitCode).Scan(&lastTS)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("check duplicate command: %w", err)
	}
	prev := parseTime(lastTS)
	if prev.IsZero() {
		return false, nil
	}
	diff := ts.Sub(prev)
	if diff < 0 {
		diff = -diff
	}
	return diff <= DefaultDuplicateWindowSeconds*time.Second, nil
}
