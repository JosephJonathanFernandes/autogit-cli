package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// SQLiteStore provides thread-safe, transactionally isolated RepoMemory persistence
// backed by a pure-Go SQLite database.
type SQLiteStore struct {
	db   *sql.DB
	path string
	fts5 bool
	mu   sync.Mutex
}

// Open opens (or creates) a SQLite RepoMemory database at path, applies pragmas,
// runs versioned migrations, and detects whether optional FTS5 support is active.
func Open(path string) (*SQLiteStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("database path must not be empty")
	}
	cleaned := filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(cleaned), 0o755); err != nil {
		return nil, fmt.Errorf("create memory db directory: %w", err)
	}

	db, err := sql.Open("sqlite", cleaned)
	if err != nil {
		return nil, fmt.Errorf("open sqlite database %q: %w", cleaned, err)
	}

	// Single connection serializes writes cleanly on Windows and avoids SQLITE_BUSY spikes.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	ctx := context.Background()
	pragmas := []string{
		`PRAGMA foreign_keys = ON`,
		`PRAGMA journal_mode = WAL`,
		`PRAGMA synchronous = NORMAL`,
		`PRAGMA busy_timeout = 5000`,
	}
	for _, p := range pragmas {
		if _, err := db.ExecContext(ctx, p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("configure sqlite (%s): %w", p, err)
		}
	}

	if err := runMigrations(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}

	fts5, err := hasTable(ctx, db, "commands_fts")
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("check optional FTS5 table: %w", err)
	}

	return &SQLiteStore{
		db:   db,
		path: cleaned,
		fts5: fts5,
	}, nil
}

// Close releases the underlying SQLite connection.
func (s *SQLiteStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// Path returns the resolved database file path.
func (s *SQLiteStore) Path() string {
	return s.path
}

// FTS5Enabled reports whether the optional commands_fts virtual table is active.
func (s *SQLiteStore) FTS5Enabled() bool {
	return s.fts5
}

// SchemaVersion returns the highest applied migration version.
func (s *SQLiteStore) SchemaVersion(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var version int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

// UpsertRepository inserts or updates a repository strictly keyed by canonical_path.
// It never merges records based on remote_url.
func (s *SQLiteStore) UpsertRepository(ctx context.Context, id RepoIdentity) (*Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin upsert repository tx: %w", err)
	}
	repo, err := upsertRepositoryTx(ctx, tx, id, time.Now().UTC())
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit upsert repository tx: %w", err)
	}
	return repo, nil
}

func upsertRepositoryTx(ctx context.Context, tx *sql.Tx, id RepoIdentity, now time.Time) (*Repository, error) {
	if strings.TrimSpace(id.CanonicalPath) == "" {
		return nil, fmt.Errorf("canonical_path must not be empty")
	}
	root := filepath.Clean(id.RootPath)
	display := strings.TrimSpace(id.DisplayName)
	if display == "" {
		display = filepath.Base(root)
	}
	nowStr := now.UTC().Format(time.RFC3339Nano)

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO repositories (root_path, canonical_path, display_name, remote_url, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(canonical_path) DO UPDATE SET
			root_path = excluded.root_path,
			display_name = excluded.display_name,
			remote_url = excluded.remote_url,
			last_seen = excluded.last_seen
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare upsert repository: %w", err)
	}
	defer stmt.Close()

	if _, err := stmt.ExecContext(ctx, root, id.CanonicalPath, display, strings.TrimSpace(id.RemoteURL), nowStr, nowStr); err != nil {
		return nil, fmt.Errorf("upsert repository %q: %w", id.CanonicalPath, err)
	}

	return getRepositoryByCanonicalTx(ctx, tx, id.CanonicalPath)
}

func getRepositoryByCanonicalTx(ctx context.Context, tx *sql.Tx, canonical string) (*Repository, error) {
	var r Repository
	var firstStr, lastStr string
	err := tx.QueryRowContext(ctx, `
		SELECT id, root_path, canonical_path, display_name, remote_url, first_seen, last_seen
		FROM repositories
		WHERE canonical_path = ?
	`, canonical).Scan(&r.ID, &r.RootPath, &r.CanonicalPath, &r.DisplayName, &r.RemoteURL, &firstStr, &lastStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("query repository %q: %w", canonical, err)
	}
	r.FirstSeen = parseTime(firstStr)
	r.LastSeen = parseTime(lastStr)
	return &r, nil
}

// GetRepositoryByCanonicalPath looks up a repository by its canonical path.
func (s *SQLiteStore) GetRepositoryByCanonicalPath(ctx context.Context, canonical string) (*Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var r Repository
	var firstStr, lastStr string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, root_path, canonical_path, display_name, remote_url, first_seen, last_seen
		FROM repositories
		WHERE canonical_path = ?
	`, canonical).Scan(&r.ID, &r.RootPath, &r.CanonicalPath, &r.DisplayName, &r.RemoteURL, &firstStr, &lastStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get repository by canonical path: %w", err)
	}
	r.FirstSeen = parseTime(firstStr)
	r.LastSeen = parseTime(lastStr)
	return &r, nil
}

// GetRepositoryByID looks up a repository by numeric primary key.
func (s *SQLiteStore) GetRepositoryByID(ctx context.Context, id int64) (*Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var r Repository
	var firstStr, lastStr string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, root_path, canonical_path, display_name, remote_url, first_seen, last_seen
		FROM repositories
		WHERE id = ?
	`, id).Scan(&r.ID, &r.RootPath, &r.CanonicalPath, &r.DisplayName, &r.RemoteURL, &firstStr, &lastStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get repository by id %d: %w", id, err)
	}
	r.FirstSeen = parseTime(firstStr)
	r.LastSeen = parseTime(lastStr)
	return &r, nil
}

// ListRepositories returns all tracked repositories ordered by most recent activity.
func (s *SQLiteStore) ListRepositories(ctx context.Context) ([]Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, root_path, canonical_path, display_name, remote_url, first_seen, last_seen
		FROM repositories
		ORDER BY last_seen DESC, id DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	defer rows.Close()

	var out []Repository
	for rows.Next() {
		var r Repository
		var firstStr, lastStr string
		if err := rows.Scan(&r.ID, &r.RootPath, &r.CanonicalPath, &r.DisplayName, &r.RemoteURL, &firstStr, &lastStr); err != nil {
			return nil, fmt.Errorf("scan repository: %w", err)
		}
		r.FirstSeen = parseTime(firstStr)
		r.LastSeen = parseTime(lastStr)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate repositories: %w", err)
	}
	return out, nil
}

// FindRelocationCandidates lists tracked repositories sharing the given non-empty
// remoteURL along with whether each recorded root_path still exists on disk.
// Callers must never auto-merge candidates; relocation requires explicit user action.
func (s *SQLiteStore) FindRelocationCandidates(ctx context.Context, remoteURL string) ([]RelocationCandidate, error) {
	trimmed := strings.TrimSpace(remoteURL)
	if trimmed == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, root_path, canonical_path, display_name, remote_url, first_seen, last_seen
		FROM repositories
		WHERE remote_url = ?
		ORDER BY last_seen DESC, id DESC
	`, trimmed)
	if err != nil {
		return nil, fmt.Errorf("find relocation candidates: %w", err)
	}
	defer rows.Close()

	var out []RelocationCandidate
	for rows.Next() {
		var r Repository
		var firstStr, lastStr string
		if err := rows.Scan(&r.ID, &r.RootPath, &r.CanonicalPath, &r.DisplayName, &r.RemoteURL, &firstStr, &lastStr); err != nil {
			return nil, fmt.Errorf("scan relocation candidate: %w", err)
		}
		r.FirstSeen = parseTime(firstStr)
		r.LastSeen = parseTime(lastStr)
		_, statErr := os.Stat(r.RootPath)
		out = append(out, RelocationCandidate{
			Repository:    r,
			OldPathExists: statErr == nil,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate relocation candidates: %w", err)
	}
	return out, nil
}

// RelocateRepository explicitly updates an existing repository record to a new
// working-tree root path inside a transaction. It returns ErrTargetPathExists if
// another repository already owns the target canonical path.
func (s *SQLiteStore) RelocateRepository(ctx context.Context, repoID int64, newRootPath string) (*Repository, error) {
	canonical, err := NormalizeCanonicalPath(newRootPath)
	if err != nil {
		return nil, fmt.Errorf("normalize new root path %q: %w", newRootPath, err)
	}
	cleanedRoot := filepath.Clean(newRootPath)
	display := filepath.Base(cleanedRoot)
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin relocate repository tx: %w", err)
	}

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM repositories WHERE id = ?`, repoID).Scan(&exists); err != nil {
		_ = tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("check repository %d: %w", repoID, err)
	}

	var otherID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM repositories WHERE canonical_path = ? AND id <> ?`, canonical, repoID).Scan(&otherID)
	if err == nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("%w: %s (repo id %d)", ErrTargetPathExists, canonical, otherID)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return nil, fmt.Errorf("check target canonical path: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE repositories
		SET root_path = ?, canonical_path = ?, display_name = ?, last_seen = ?
		WHERE id = ?
	`, cleanedRoot, canonical, display, nowStr, repoID); err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("update relocated repository: %w", err)
	}

	repo, err := getRepositoryByCanonicalTx(ctx, tx, canonical)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit relocate repository tx: %w", err)
	}
	return repo, nil
}

// UpsertSession creates or refreshes a terminal session record.
func (s *SQLiteStore) UpsertSession(ctx context.Context, sess Session) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin upsert session tx: %w", err)
	}
	res, err := upsertSessionTx(ctx, tx, sess)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit upsert session tx: %w", err)
	}
	return res, nil
}

func upsertSessionTx(ctx context.Context, tx *sql.Tx, sess Session) (*Session, error) {
	if strings.TrimSpace(sess.ID) == "" {
		return nil, fmt.Errorf("session id must not be empty")
	}
	started := sess.StartedAt.UTC()
	if started.IsZero() {
		started = time.Now().UTC()
	}
	lastAct := sess.LastActivity.UTC()
	if lastAct.IsZero() {
		lastAct = started
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO sessions (id, repo_id, shell, started_at, last_activity)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			repo_id = excluded.repo_id,
			shell = CASE WHEN excluded.shell <> '' THEN excluded.shell ELSE sessions.shell END,
			last_activity = excluded.last_activity
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare upsert session: %w", err)
	}
	defer stmt.Close()

	if _, err := stmt.ExecContext(ctx, sess.ID, sess.RepoID, sess.Shell, started.Format(time.RFC3339Nano), lastAct.Format(time.RFC3339Nano)); err != nil {
		return nil, fmt.Errorf("upsert session %q: %w", sess.ID, err)
	}

	var out Session
	var startStr, actStr string
	err = tx.QueryRowContext(ctx, `
		SELECT id, repo_id, shell, started_at, last_activity
		FROM sessions
		WHERE id = ?
	`, sess.ID).Scan(&out.ID, &out.RepoID, &out.Shell, &startStr, &actStr)
	if err != nil {
		return nil, fmt.Errorf("read session %q: %w", sess.ID, err)
	}
	out.StartedAt = parseTime(startStr)
	out.LastActivity = parseTime(actStr)
	return &out, nil
}

// GetSession retrieves a session by ID.
func (s *SQLiteStore) GetSession(ctx context.Context, id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out Session
	var startStr, actStr string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, repo_id, shell, started_at, last_activity
		FROM sessions
		WHERE id = ?
	`, id).Scan(&out.ID, &out.RepoID, &out.Shell, &startStr, &actStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get session %q: %w", id, err)
	}
	out.StartedAt = parseTime(startStr)
	out.LastActivity = parseTime(actStr)
	return &out, nil
}

// InsertCommand inserts a single command record inside a transaction.
func (s *SQLiteStore) InsertCommand(ctx context.Context, cmd Command) (*Command, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin insert command tx: %w", err)
	}
	out, err := insertCommandTx(ctx, tx, cmd)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit insert command tx: %w", err)
	}
	return out, nil
}

func insertCommandTx(ctx context.Context, tx *sql.Tx, cmd Command) (*Command, error) {
	ts := cmd.Timestamp.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO commands (repo_id, command, cwd, branch, exit_code, timestamp, session_id, duration_ms, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare insert command: %w", err)
	}
	defer stmt.Close()

	res, err := stmt.ExecContext(
		ctx,
		cmd.RepoID,
		cmd.Command,
		cmd.Cwd,
		cmd.Branch,
		cmd.ExitCode,
		ts.Format(time.RFC3339Nano),
		cmd.SessionID,
		cmd.DurationMS,
		cmd.Source,
	)
	if err != nil {
		return nil, fmt.Errorf("insert command: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("read inserted command id: %w", err)
	}
	cmd.ID = id
	cmd.Timestamp = ts
	return &cmd, nil
}

// RecentCommands returns commands strictly scoped to repoID, ordered newest first.
func (s *SQLiteStore) RecentCommands(ctx context.Context, repoID int64, opts ListOptions) ([]Command, error) {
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
	} else if opts.FailedOnly {
		clauses = append(clauses, "exit_code <> 0")
	}
	if branch := strings.TrimSpace(opts.Branch); branch != "" {
		clauses = append(clauses, "branch = ?")
		args = append(args, branch)
	}
	if sess := strings.TrimSpace(opts.SessionID); sess != "" {
		clauses = append(clauses, "session_id = ?")
		args = append(args, sess)
	}
	if !opts.Since.IsZero() {
		clauses = append(clauses, "timestamp >= ?")
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}
	args = append(args, limit)

	query := fmt.Sprintf(`
		SELECT id, repo_id, command, cwd, branch, exit_code, timestamp, session_id, duration_ms, source
		FROM commands
		WHERE %s
		ORDER BY timestamp DESC, id DESC
		LIMIT ?
	`, strings.Join(clauses, " AND "))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query recent commands: %w", err)
	}
	defer rows.Close()

	var out []Command
	for rows.Next() {
		var c Command
		var tsStr string
		if err := rows.Scan(&c.ID, &c.RepoID, &c.Command, &c.Cwd, &c.Branch, &c.ExitCode, &tsStr, &c.SessionID, &c.DurationMS, &c.Source); err != nil {
			return nil, fmt.Errorf("scan command: %w", err)
		}
		c.Timestamp = parseTime(tsStr)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recent commands: %w", err)
	}
	return out, nil
}

// GetCommandByID retrieves a command strictly scoped to repoID.
func (s *SQLiteStore) GetCommandByID(ctx context.Context, repoID, id int64) (*Command, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var c Command
	var tsStr string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, repo_id, command, cwd, branch, exit_code, timestamp, session_id, duration_ms, source
		FROM commands
		WHERE repo_id = ? AND id = ?
	`, repoID, id).Scan(&c.ID, &c.RepoID, &c.Command, &c.Cwd, &c.Branch, &c.ExitCode, &tsStr, &c.SessionID, &c.DurationMS, &c.Source)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get command %d: %w", id, err)
	}
	c.Timestamp = parseTime(tsStr)
	return &c, nil
}

// CountCommands returns the total number of commands stored for repoID.
func (s *SQLiteStore) CountCommands(ctx context.Context, repoID int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM commands WHERE repo_id = ?`, repoID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count commands for repo %d: %w", repoID, err)
	}
	return count, nil
}

func hasTable(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var found string
	err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&found)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return found == name, nil
}

func parseTime(raw string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}
