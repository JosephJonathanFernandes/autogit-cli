package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PinnedCommand represents a bookmarked command inside a single repository.
type PinnedCommand struct {
	ID        int64     `json:"id"`
	RepoID    int64     `json:"repo_id"`
	CommandID int64     `json:"command_id"`
	Label     string    `json:"label,omitempty"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Command   Command   `json:"command"`
}

// PinCommand bookmarks commandID strictly under repoID. If the command is already
// pinned in this repository, its label and note are updated.
func (s *SQLiteStore) PinCommand(ctx context.Context, repoID, commandID int64, label, note string) (*PinnedCommand, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	trimmedLabel := strings.TrimSpace(label)
	trimmedNote := strings.TrimSpace(note)

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin pin command tx: %w", err)
	}

	var c Command
	var tsStr string
	err = tx.QueryRowContext(ctx, `
		SELECT id, repo_id, command, cwd, branch, exit_code, timestamp, session_id, duration_ms, source
		FROM commands
		WHERE repo_id = ? AND id = ?
	`, repoID, commandID).Scan(&c.ID, &c.RepoID, &c.Command, &c.Cwd, &c.Branch, &c.ExitCode, &tsStr, &c.SessionID, &c.DurationMS, &c.Source)
	if err != nil {
		_ = tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: command %d in repository %d", ErrNotFound, commandID, repoID)
		}
		return nil, fmt.Errorf("verify command %d for pin: %w", commandID, err)
	}
	c.Timestamp = parseTime(tsStr)

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO command_pins (repo_id, command_id, label, note, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(repo_id, command_id) DO UPDATE SET
			label = excluded.label,
			note = excluded.note
	`, repoID, commandID, trimmedLabel, trimmedNote, nowStr); err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("upsert command pin: %w", err)
	}

	var pin PinnedCommand
	var createdStr string
	if err := tx.QueryRowContext(ctx, `
		SELECT id, repo_id, command_id, label, note, created_at
		FROM command_pins
		WHERE repo_id = ? AND command_id = ?
	`, repoID, commandID).Scan(&pin.ID, &pin.RepoID, &pin.CommandID, &pin.Label, &pin.Note, &createdStr); err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("read command pin: %w", err)
	}
	pin.CreatedAt = parseTime(createdStr)
	pin.Command = c

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit pin command tx: %w", err)
	}
	return &pin, nil
}

// UnpinCommand removes a bookmark strictly under repoID.
func (s *SQLiteStore) UnpinCommand(ctx context.Context, repoID, commandID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.ExecContext(ctx, `DELETE FROM command_pins WHERE repo_id = ? AND command_id = ?`, repoID, commandID)
	if err != nil {
		return fmt.Errorf("unpin command %d: %w", commandID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("read unpin rows affected: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: pinned command %d in repository %d", ErrNotFound, commandID, repoID)
	}
	return nil
}

// ListPinnedCommands returns all pinned commands strictly for repoID, newest pin first.
func (s *SQLiteStore) ListPinnedCommands(ctx context.Context, repoID int64) ([]PinnedCommand, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, `
		SELECT
			p.id, p.repo_id, p.command_id, p.label, p.note, p.created_at,
			c.id, c.repo_id, c.command, c.cwd, c.branch, c.exit_code, c.timestamp, c.session_id, c.duration_ms, c.source
		FROM command_pins p
		JOIN commands c ON c.id = p.command_id
		WHERE p.repo_id = ?
		ORDER BY p.created_at DESC, p.id DESC
	`, repoID)
	if err != nil {
		return nil, fmt.Errorf("list pinned commands: %w", err)
	}
	defer rows.Close()

	var out []PinnedCommand
	for rows.Next() {
		var p PinnedCommand
		var createdStr, cmdTSStr string
		if err := rows.Scan(
			&p.ID, &p.RepoID, &p.CommandID, &p.Label, &p.Note, &createdStr,
			&p.Command.ID, &p.Command.RepoID, &p.Command.Command, &p.Command.Cwd,
			&p.Command.Branch, &p.Command.ExitCode, &cmdTSStr, &p.Command.SessionID,
			&p.Command.DurationMS, &p.Command.Source,
		); err != nil {
			return nil, fmt.Errorf("scan pinned command: %w", err)
		}
		p.CreatedAt = parseTime(createdStr)
		p.Command.Timestamp = parseTime(cmdTSStr)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pinned commands: %w", err)
	}
	return out, nil
}
