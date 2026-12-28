package memory

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type migration struct {
	version int
	name    string
	apply   func(ctx context.Context, tx *sql.Tx) error
}

var migrations = []migration{
	{
		version: 1,
		name:    "001_initial_schema",
		apply:   applyInitialSchema,
	},
	{
		version: 2,
		name:    "002_optional_fts5",
		apply:   applyOptionalFTS5,
	},
	{
		version: 3,
		name:    "003_command_pins",
		apply:   applyCommandPinsSchema,
	},
}

// LatestSchemaVersion returns the highest migration version compiled into this binary.
func LatestSchemaVersion() int {
	if len(migrations) == 0 {
		return 0
	}
	return migrations[len(migrations)-1].version
}

func runMigrations(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			applied_at TEXT NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("create schema_migrations table: %w", err)
	}

	applied := make(map[int]bool)
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("query schema_migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan schema migration version: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close schema_migrations rows: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate schema_migrations: %w", err)
	}

	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d (%s): %w", m.version, m.name, err)
		}
		if err := m.apply(ctx, tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
			m.version,
			m.name,
			time.Now().UTC().Format(time.RFC3339Nano),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %d (%s): %w", m.version, m.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d (%s): %w", m.version, m.name, err)
		}
	}

	return nil
}

func applyInitialSchema(ctx context.Context, tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS repositories (
			id             INTEGER PRIMARY KEY AUTOINCREMENT,
			root_path      TEXT NOT NULL,
			canonical_path TEXT NOT NULL UNIQUE,
			display_name   TEXT NOT NULL,
			remote_url     TEXT NOT NULL DEFAULT '',
			first_seen     TEXT NOT NULL,
			last_seen      TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id            TEXT PRIMARY KEY,
			repo_id       INTEGER NOT NULL,
			shell         TEXT NOT NULL DEFAULT '',
			started_at    TEXT NOT NULL,
			last_activity TEXT NOT NULL,
			FOREIGN KEY (repo_id) REFERENCES repositories(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS commands (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			repo_id     INTEGER NOT NULL,
			command     TEXT NOT NULL,
			cwd         TEXT NOT NULL,
			branch      TEXT NOT NULL DEFAULT '',
			exit_code   INTEGER NOT NULL DEFAULT 0,
			timestamp   TEXT NOT NULL,
			session_id  TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			source      TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (repo_id) REFERENCES repositories(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS workflows (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			repo_id     INTEGER NOT NULL,
			name        TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			created_at  TEXT NOT NULL,
			UNIQUE (repo_id, name),
			FOREIGN KEY (repo_id) REFERENCES repositories(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS workflow_commands (
			workflow_id INTEGER NOT NULL,
			command_id  INTEGER NOT NULL,
			position    INTEGER NOT NULL,
			PRIMARY KEY (workflow_id, position),
			FOREIGN KEY (workflow_id) REFERENCES workflows(id) ON DELETE CASCADE,
			FOREIGN KEY (command_id) REFERENCES commands(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_repositories_remote_url ON repositories(remote_url)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_repo ON sessions(repo_id)`,
		`CREATE INDEX IF NOT EXISTS idx_commands_repo_ts ON commands(repo_id, timestamp DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_commands_repo_cmd ON commands(repo_id, command)`,
		`CREATE INDEX IF NOT EXISTS idx_commands_session ON commands(session_id)`,
	}

	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// applyOptionalFTS5 probes FTS5 availability experimentally before creating the
// virtual table and sync triggers. If FTS5 is unavailable in the SQLite build,
// the migration succeeds cleanly and RepoMemory continues with ordinary indexed storage.
func applyOptionalFTS5(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `CREATE VIRTUAL TABLE IF NOT EXISTS _autogit_fts5_probe USING fts5(x)`); err != nil {
		// FTS5 is optional; leave indexed storage in place without failing migration.
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS _autogit_fts5_probe`); err != nil {
		return err
	}

	stmts := []string{
		`CREATE VIRTUAL TABLE IF NOT EXISTS commands_fts USING fts5(
			command,
			content='commands',
			content_rowid='id'
		)`,
		`CREATE TRIGGER IF NOT EXISTS commands_ai AFTER INSERT ON commands BEGIN
			INSERT INTO commands_fts(rowid, command) VALUES (new.id, new.command);
		END`,
		`CREATE TRIGGER IF NOT EXISTS commands_ad AFTER DELETE ON commands BEGIN
			INSERT INTO commands_fts(commands_fts, rowid, command) VALUES ('delete', old.id, old.command);
		END`,
		`CREATE TRIGGER IF NOT EXISTS commands_au AFTER UPDATE OF command ON commands BEGIN
			INSERT INTO commands_fts(commands_fts, rowid, command) VALUES ('delete', old.id, old.command);
			INSERT INTO commands_fts(rowid, command) VALUES (new.id, new.command);
		END`,
	}

	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func applyCommandPinsSchema(ctx context.Context, tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS command_pins (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			repo_id    INTEGER NOT NULL,
			command_id INTEGER NOT NULL,
			label      TEXT NOT NULL DEFAULT '',
			note       TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			UNIQUE (repo_id, command_id),
			FOREIGN KEY (repo_id) REFERENCES repositories(id) ON DELETE CASCADE,
			FOREIGN KEY (command_id) REFERENCES commands(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_command_pins_repo ON command_pins(repo_id, created_at DESC)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}
