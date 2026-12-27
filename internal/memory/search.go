package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SearchOptions configures repository-scoped command search.
type SearchOptions struct {
	Query       string
	Limit       int
	SuccessOnly bool
	Branch      string
}

// SearchCommands searches commands strictly scoped to repoID.
// When FTS5 is active, it queries commands_fts first using safely quoted tokens;
// if FTS5 is disabled or returns no rows (e.g. punctuation/path substrings like
// "./cmd/autogit" or "--test-dir"), it falls back to case-insensitive LIKE.
func (s *SQLiteStore) SearchCommands(ctx context.Context, repoID int64, opts SearchOptions) ([]Command, error) {
	queryText := strings.TrimSpace(opts.Query)
	if queryText == "" {
		return s.RecentCommands(ctx, repoID, ListOptions{
			Limit:       opts.Limit,
			SuccessOnly: opts.SuccessOnly,
			Branch:      opts.Branch,
		})
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.fts5 {
		if ftsQuery := buildSafeFTS5Query(queryText); ftsQuery != "" {
			results, err := s.searchFTS5Locked(ctx, repoID, ftsQuery, limit, opts.SuccessOnly, opts.Branch)
			if err == nil && len(results) > 0 {
				return results, nil
			}
		}
	}

	return s.searchLikeLocked(ctx, repoID, queryText, limit, opts.SuccessOnly, opts.Branch)
}

func (s *SQLiteStore) searchFTS5Locked(ctx context.Context, repoID int64, ftsQuery string, limit int, successOnly bool, branch string) ([]Command, error) {
	clauses := []string{"c.repo_id = ?", "commands_fts MATCH ?"}
	args := []any{repoID, ftsQuery}
	if successOnly {
		clauses = append(clauses, "c.exit_code = 0")
	}
	if b := strings.TrimSpace(branch); b != "" {
		clauses = append(clauses, "c.branch = ?")
		args = append(args, b)
	}
	args = append(args, limit)

	sqlQuery := fmt.Sprintf(`
		SELECT c.id, c.repo_id, c.command, c.cwd, c.branch, c.exit_code, c.timestamp, c.session_id, c.duration_ms, c.source
		FROM commands c
		JOIN commands_fts ON commands_fts.rowid = c.id
		WHERE %s
		ORDER BY c.timestamp DESC, c.id DESC
		LIMIT ?
	`, strings.Join(clauses, " AND "))

	rows, err := s.db.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCommandRows(rows)
}

func (s *SQLiteStore) searchLikeLocked(ctx context.Context, repoID int64, rawQuery string, limit int, successOnly bool, branch string) ([]Command, error) {
	pattern := "%" + escapeLikePattern(strings.ToLower(rawQuery)) + "%"
	clauses := []string{"repo_id = ?", `LOWER(command) LIKE ? ESCAPE '\'`}
	args := []any{repoID, pattern}
	if successOnly {
		clauses = append(clauses, "exit_code = 0")
	}
	if b := strings.TrimSpace(branch); b != "" {
		clauses = append(clauses, "branch = ?")
		args = append(args, b)
	}
	args = append(args, limit)

	sqlQuery := fmt.Sprintf(`
		SELECT id, repo_id, command, cwd, branch, exit_code, timestamp, session_id, duration_ms, source
		FROM commands
		WHERE %s
		ORDER BY timestamp DESC, id DESC
		LIMIT ?
	`, strings.Join(clauses, " AND "))

	rows, err := s.db.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("search commands: %w", err)
	}
	defer rows.Close()
	return scanCommandRows(rows)
}

func scanCommandRows(rows *sql.Rows) ([]Command, error) {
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
		return nil, fmt.Errorf("iterate commands: %w", err)
	}
	return out, nil
}

// buildSafeFTS5Query splits input into whitespace tokens and double-quotes each
// token (escaping embedded quotes) so FTS5 operators, hyphens, slashes, and
// colons never trigger syntax errors.
func buildSafeFTS5Query(input string) string {
	fields := strings.Fields(input)
	if len(fields) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(fields))
	for _, f := range fields {
		cleaned := strings.ReplaceAll(f, `"`, `""`)
		if cleaned == "" {
			continue
		}
		quoted = append(quoted, `"`+cleaned+`"`)
	}
	return strings.Join(quoted, " AND ")
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		`%`, `\%`,
		`_`, `\_`,
	)
	return r.Replace(s)
}

// ResolveRepository finds a tracked repository by canonical path first, or by
// unique case-insensitive display name. If multiple repositories share the same
// display name, it returns an explicit error instead of guessing.
func (s *SQLiteStore) ResolveRepository(ctx context.Context, selector string) (*Repository, error) {
	trimmed := strings.TrimSpace(selector)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty repository selector", ErrNotFound)
	}

	if canonical, err := NormalizeCanonicalPath(trimmed); err == nil {
		repo, getErr := s.GetRepositoryByCanonicalPath(ctx, canonical)
		if getErr == nil {
			return repo, nil
		}
		if !errors.Is(getErr, ErrNotFound) {
			return nil, getErr
		}
	}

	repos, err := s.ListRepositories(ctx)
	if err != nil {
		return nil, err
	}

	target := strings.ToLower(trimmed)
	var matches []Repository
	for _, r := range repos {
		if strings.ToLower(r.DisplayName) == target {
			matches = append(matches, r)
		}
	}

	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("%w: repository %q", ErrNotFound, selector)
	case 1:
		r := matches[0]
		return &r, nil
	default:
		paths := make([]string, 0, len(matches))
		for _, m := range matches {
			paths = append(paths, m.RootPath)
		}
		return nil, fmt.Errorf("ambiguous repository name %q matches multiple paths (%s); specify the full path with --repo", selector, strings.Join(paths, ", "))
	}
}
