package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// SearchOptions configures repository-scoped command search.
type SearchOptions struct {
	Query           string
	Limit           int
	SuccessOnly     bool
	Branch          string
	Since           time.Time
	Rank            bool
	NaturalLanguage bool
}

var nlStopWords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "at": true,
	"command": true, "commands": true, "did": true, "do": true, "find": true,
	"for": true, "from": true, "how": true, "i": true, "in": true, "is": true,
	"last": true, "me": true, "my": true, "of": true, "on": true, "repo": true,
	"repository": true, "run": true, "show": true, "that": true, "the": true,
	"this": true, "time": true, "to": true, "used": true, "using": true,
	"was": true, "what": true, "when": true, "where": true, "which": true,
	"with": true,
}

var nlSynonyms = map[string][]string{
	"migrate":    {"migrate", "migration", "alembic", "prisma"},
	"migration":  {"migrate", "migration", "alembic", "prisma"},
	"migrations": {"migrate", "migration", "alembic", "prisma"},
	"database":   {"db", "database", "sql", "sqlite", "postgres", "migrate", "alembic", "prisma"},
	"db":         {"db", "database", "sql", "sqlite", "postgres", "migrate"},
	"test":       {"test", "pytest", "ctest", "jest", "vitest"},
	"tests":      {"test", "pytest", "ctest", "jest", "vitest"},
	"testing":    {"test", "pytest", "ctest", "jest", "vitest"},
	"container":  {"docker", "compose", "podman"},
	"containers": {"docker", "compose", "podman"},
	"docker":     {"docker", "compose"},
	"compile":    {"build", "cmake", "compile"},
	"compiling":  {"build", "cmake", "compile"},
	"build":      {"build", "cmake", "compile"},
	"format":     {"gofmt", "fmt", "prettier", "black"},
	"formatting": {"gofmt", "fmt", "prettier", "black"},
	"lint":       {"vet", "lint", "eslint", "flake8", "ruff"},
	"linting":    {"vet", "lint", "eslint", "flake8", "ruff"},
	"install":    {"install", "pip", "npm", "pnpm", "go"},
	"deploy":     {"deploy", "release", "publish", "push"},
}

// ExpandNaturalQuery converts a free-form developer question into a deduplicated
// list of local search terms using deterministic stop-word removal and synonym
// expansion. No external APIs or models are ever called.
func ExpandNaturalQuery(raw string) []string {
	cleaned := strings.NewReplacer(
		"?", " ",
		"!", " ",
		",", " ",
		";", " ",
		"(", " ",
		")", " ",
		`"`, " ",
		"'", " ",
	).Replace(strings.ToLower(strings.TrimSpace(raw)))

	fields := strings.Fields(cleaned)
	seen := make(map[string]bool)
	var terms []string
	add := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" || seen[tok] {
			return
		}
		seen[tok] = true
		terms = append(terms, tok)
	}

	for _, f := range fields {
		if nlStopWords[f] {
			continue
		}
		add(f)
		if syns, ok := nlSynonyms[f]; ok {
			for _, syn := range syns {
				add(syn)
			}
		}
	}

	// If every word was a stop word, fall back to the original tokens.
	if len(terms) == 0 {
		for _, f := range fields {
			add(f)
		}
	}
	return terms
}

// SearchCommands searches commands strictly scoped to repoID.
// When FTS5 is active, it queries commands_fts first using safely quoted tokens;
// if FTS5 is disabled or returns no rows (e.g. punctuation/path substrings like
// "./cmd/autogit" or "--test-dir"), it falls back to case-insensitive LIKE.
// When Rank or NaturalLanguage is true, candidates are scored deterministically by
// token coverage, exact substring match, frequency, exit success, and recency.
func (s *SQLiteStore) SearchCommands(ctx context.Context, repoID int64, opts SearchOptions) ([]Command, error) {
	queryText := strings.TrimSpace(opts.Query)
	if queryText == "" {
		return s.RecentCommands(ctx, repoID, ListOptions{
			Limit:       opts.Limit,
			SuccessOnly: opts.SuccessOnly,
			Branch:      opts.Branch,
			Since:       opts.Since,
		})
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}

	if opts.Rank || opts.NaturalLanguage {
		return s.searchRanked(ctx, repoID, queryText, limit, opts)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.fts5 {
		if ftsQuery := buildSafeFTS5Query(queryText); ftsQuery != "" {
			results, err := s.searchFTS5Locked(ctx, repoID, ftsQuery, limit, opts.SuccessOnly, opts.Branch, opts.Since)
			if err == nil && len(results) > 0 {
				return results, nil
			}
		}
	}

	return s.searchLikeLocked(ctx, repoID, queryText, limit, opts.SuccessOnly, opts.Branch, opts.Since)
}

func (s *SQLiteStore) searchRanked(ctx context.Context, repoID int64, queryText string, limit int, opts SearchOptions) ([]Command, error) {
	var terms []string
	if opts.NaturalLanguage {
		terms = ExpandNaturalQuery(queryText)
	} else {
		for _, f := range strings.Fields(strings.ToLower(queryText)) {
			terms = append(terms, f)
		}
	}
	if len(terms) == 0 {
		return nil, nil
	}

	candidateLimit := limit * 10
	if candidateLimit < 200 {
		candidateLimit = 200
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var candidates []Command
	if s.fts5 {
		if ftsQuery := buildSafeFTS5OrQuery(terms); ftsQuery != "" {
			results, err := s.searchFTS5Locked(ctx, repoID, ftsQuery, candidateLimit, opts.SuccessOnly, opts.Branch, opts.Since)
			if err == nil && len(results) > 0 {
				candidates = results
			}
		}
	}
	if len(candidates) == 0 {
		results, err := s.searchLikeAnyLocked(ctx, repoID, terms, candidateLimit, opts.SuccessOnly, opts.Branch, opts.Since)
		if err != nil {
			return nil, err
		}
		candidates = results
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	// Gather frequency counts strictly within repoID for ranking.
	freqMap := make(map[string]int, len(candidates))
	rows, err := s.db.QueryContext(ctx, `SELECT command, COUNT(*) FROM commands WHERE repo_id = ? GROUP BY command`, repoID)
	if err == nil {
		for rows.Next() {
			var cmd string
			var cnt int
			if scanErr := rows.Scan(&cmd, &cnt); scanErr == nil {
				freqMap[cmd] = cnt
			}
		}
		_ = rows.Close()
	}

	lowerRaw := strings.ToLower(queryText)
	now := time.Now().UTC()

	type scored struct {
		cmd   Command
		score float64
	}
	scoredList := make([]scored, 0, len(candidates))
	for _, c := range candidates {
		lowerCmd := strings.ToLower(c.Command)
		matchedTokens := 0
		for _, tok := range terms {
			if strings.Contains(lowerCmd, tok) {
				matchedTokens++
			}
		}
		if matchedTokens == 0 && !strings.Contains(lowerCmd, lowerRaw) {
			continue
		}

		coverage := float64(matchedTokens) / float64(len(terms))
		exactBoost := 0.0
		if strings.Contains(lowerCmd, lowerRaw) {
			exactBoost = 2.0
		}
		freqScore := math.Log2(1.0 + float64(freqMap[c.Command]))
		successBonus := 0.0
		if c.ExitCode == 0 {
			successBonus = 1.0
		}
		ageDays := 0.0
		if !c.Timestamp.IsZero() && now.After(c.Timestamp) {
			ageDays = now.Sub(c.Timestamp).Hours() / 24.0
		}
		recency := 1.0 / (1.0 + ageDays/7.0)

		total := (coverage * 3.0) + exactBoost + freqScore + successBonus + recency
		scoredList = append(scoredList, scored{cmd: c, score: total})
	}

	sort.Slice(scoredList, func(i, j int) bool {
		if math.Abs(scoredList[i].score-scoredList[j].score) > 1e-9 {
			return scoredList[i].score > scoredList[j].score
		}
		if !scoredList[i].cmd.Timestamp.Equal(scoredList[j].cmd.Timestamp) {
			return scoredList[i].cmd.Timestamp.After(scoredList[j].cmd.Timestamp)
		}
		return scoredList[i].cmd.ID > scoredList[j].cmd.ID
	})

	if len(scoredList) > limit {
		scoredList = scoredList[:limit]
	}
	out := make([]Command, len(scoredList))
	for i, sc := range scoredList {
		out[i] = sc.cmd
	}
	return out, nil
}

func (s *SQLiteStore) searchFTS5Locked(ctx context.Context, repoID int64, ftsQuery string, limit int, successOnly bool, branch string, since time.Time) ([]Command, error) {
	clauses := []string{"c.repo_id = ?", "commands_fts MATCH ?"}
	args := []any{repoID, ftsQuery}
	if successOnly {
		clauses = append(clauses, "c.exit_code = 0")
	}
	if b := strings.TrimSpace(branch); b != "" {
		clauses = append(clauses, "c.branch = ?")
		args = append(args, b)
	}
	if !since.IsZero() {
		clauses = append(clauses, "c.timestamp >= ?")
		args = append(args, since.UTC().Format(time.RFC3339Nano))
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

func (s *SQLiteStore) searchLikeLocked(ctx context.Context, repoID int64, rawQuery string, limit int, successOnly bool, branch string, since time.Time) ([]Command, error) {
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
	if !since.IsZero() {
		clauses = append(clauses, "timestamp >= ?")
		args = append(args, since.UTC().Format(time.RFC3339Nano))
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

func (s *SQLiteStore) searchLikeAnyLocked(ctx context.Context, repoID int64, terms []string, limit int, successOnly bool, branch string, since time.Time) ([]Command, error) {
	likeClauses := make([]string, 0, len(terms))
	args := []any{repoID}
	for _, tok := range terms {
		likeClauses = append(likeClauses, `LOWER(command) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLikePattern(strings.ToLower(tok))+"%")
	}
	clauses := []string{"repo_id = ?", "(" + strings.Join(likeClauses, " OR ") + ")"}
	if successOnly {
		clauses = append(clauses, "exit_code = 0")
	}
	if b := strings.TrimSpace(branch); b != "" {
		clauses = append(clauses, "branch = ?")
		args = append(args, b)
	}
	if !since.IsZero() {
		clauses = append(clauses, "timestamp >= ?")
		args = append(args, since.UTC().Format(time.RFC3339Nano))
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
		return nil, fmt.Errorf("search commands (ranked): %w", err)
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
	return buildSafeFTS5Joined(strings.Fields(input), " AND ")
}

func buildSafeFTS5OrQuery(tokens []string) string {
	return buildSafeFTS5Joined(tokens, " OR ")
}

func buildSafeFTS5Joined(fields []string, op string) string {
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
	return strings.Join(quoted, op)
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
