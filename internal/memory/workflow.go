package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ErrWorkflowExists is returned when creating or renaming a workflow to a name
// already present in the same repository.
var ErrWorkflowExists = errors.New("workflow name already exists in repository")

// DiscoveredWorkflow represents a recurring sequence of commands detected deterministically.
// Workflows are strictly informational and are never executed automatically.
type DiscoveredWorkflow struct {
	Category    string
	Commands    []string
	Occurrences int
	LastSeen    time.Time
}

// DiscoverOptions tunes deterministic workflow discovery.
type DiscoverOptions struct {
	MinOccurrences int
	MaxGap         time.Duration
	MinLength      int
	MaxLength      int
	SuccessOnly    bool
	Limit          int
}

// DefaultDiscoverOptions returns conservative defaults for workflow detection.
func DefaultDiscoverOptions() DiscoverOptions {
	return DiscoverOptions{
		MinOccurrences: 2,
		MaxGap:         10 * time.Minute,
		MinLength:      2,
		MaxLength:      4,
		SuccessOnly:    true,
		Limit:          10,
	}
}

// WorkflowDetail pairs a saved workflow header with its ordered commands.
type WorkflowDetail struct {
	Workflow Workflow
	Commands []Command
}

// DiscoverWorkflows detects recurring command sequences strictly within repoID
// using execution order, session boundaries, temporal proximity, and exit status.
func (s *SQLiteStore) DiscoverWorkflows(ctx context.Context, repoID int64, opts DiscoverOptions) ([]DiscoveredWorkflow, error) {
	defaults := DefaultDiscoverOptions()
	if opts.MinOccurrences <= 0 {
		opts.MinOccurrences = defaults.MinOccurrences
	}
	if opts.MaxGap <= 0 {
		opts.MaxGap = defaults.MaxGap
	}
	if opts.MinLength < 2 {
		opts.MinLength = defaults.MinLength
	}
	if opts.MaxLength < opts.MinLength {
		opts.MaxLength = opts.MinLength
		if opts.MaxLength < defaults.MaxLength {
			opts.MaxLength = defaults.MaxLength
		}
	}
	if opts.Limit <= 0 {
		opts.Limit = defaults.Limit
	}

	s.mu.Lock()
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, repo_id, command, cwd, branch, exit_code, timestamp, session_id, duration_ms, source
		FROM commands
		WHERE repo_id = ?
		ORDER BY timestamp ASC, id ASC
	`, repoID)
	if err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("load commands for workflow discovery: %w", err)
	}
	cmds, err := scanCommandRows(rows)
	_ = rows.Close()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	runs := splitIntoRuns(cmds, opts.MaxGap, opts.SuccessOnly)

	type seqEntry struct {
		keys        []string
		display     []string
		occurrences int
		lastSeen    time.Time
	}
	freq := make(map[string]*seqEntry)

	for _, run := range runs {
		if len(run) < opts.MinLength {
			continue
		}
		normKeys := make([]string, len(run))
		display := make([]string, len(run))
		for i, c := range run {
			normKeys[i] = normalizeCommandForMatch(c.Command)
			display[i] = strings.TrimSpace(c.Command)
		}

		seenInRun := make(map[string]bool)
		for length := opts.MinLength; length <= opts.MaxLength && length <= len(run); length++ {
			for start := 0; start+length <= len(run); start++ {
				sliceKeys := normKeys[start : start+length]
				if allIdentical(sliceKeys) {
					continue
				}
				sig := strings.Join(sliceKeys, "\x1f")
				if seenInRun[sig] {
					continue
				}
				seenInRun[sig] = true

				ts := run[start+length-1].Timestamp
				entry, ok := freq[sig]
				if !ok {
					kCopy := make([]string, length)
					copy(kCopy, sliceKeys)
					dCopy := make([]string, length)
					copy(dCopy, display[start:start+length])
					freq[sig] = &seqEntry{
						keys:        kCopy,
						display:     dCopy,
						occurrences: 1,
						lastSeen:    ts,
					}
				} else {
					entry.occurrences++
					if ts.After(entry.lastSeen) {
						entry.lastSeen = ts
					}
				}
			}
		}
	}

	var candidates []*seqEntry
	for _, entry := range freq {
		if entry.occurrences >= opts.MinOccurrences {
			candidates = append(candidates, entry)
		}
	}

	// Remove shorter sequences strictly subsumed by a longer sequence with >= occurrences.
	filtered := make([]DiscoveredWorkflow, 0, len(candidates))
	for i, a := range candidates {
		subsumed := false
		for j, b := range candidates {
			if i == j || len(b.keys) <= len(a.keys) || b.occurrences < a.occurrences {
				continue
			}
			if isContiguousSubsequence(a.keys, b.keys) {
				subsumed = true
				break
			}
		}
		if !subsumed {
			filtered = append(filtered, DiscoveredWorkflow{
				Category:    classifyWorkflowCategory(a.display),
				Commands:    a.display,
				Occurrences: a.occurrences,
				LastSeen:    a.lastSeen,
			})
		}
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Occurrences != filtered[j].Occurrences {
			return filtered[i].Occurrences > filtered[j].Occurrences
		}
		if len(filtered[i].Commands) != len(filtered[j].Commands) {
			return len(filtered[i].Commands) > len(filtered[j].Commands)
		}
		return filtered[i].LastSeen.After(filtered[j].LastSeen)
	})

	if len(filtered) > opts.Limit {
		filtered = filtered[:opts.Limit]
	}
	return filtered, nil
}

// CreateWorkflow persists a named workflow inside repoID after verifying every
// referenced commandID exists under repoID.
func (s *SQLiteStore) CreateWorkflow(ctx context.Context, repoID int64, name, description string, commandIDs []int64) (*WorkflowDetail, error) {
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return nil, fmt.Errorf("workflow name must not be empty")
	}
	if len(commandIDs) == 0 {
		return nil, fmt.Errorf("workflow must include at least one command ID")
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create workflow tx: %w", err)
	}

	// Verify every command belongs strictly to repoID before creating the workflow.
	cmds := make([]Command, 0, len(commandIDs))
	for _, cid := range commandIDs {
		var c Command
		var tsStr string
		err := tx.QueryRowContext(ctx, `
			SELECT id, repo_id, command, cwd, branch, exit_code, timestamp, session_id, duration_ms, source
			FROM commands
			WHERE repo_id = ? AND id = ?
		`, repoID, cid).Scan(&c.ID, &c.RepoID, &c.Command, &c.Cwd, &c.Branch, &c.ExitCode, &tsStr, &c.SessionID, &c.DurationMS, &c.Source)
		if err != nil {
			_ = tx.Rollback()
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("%w: command %d in repository %d", ErrNotFound, cid, repoID)
			}
			return nil, fmt.Errorf("verify command %d: %w", cid, err)
		}
		c.Timestamp = parseTime(tsStr)
		cmds = append(cmds, c)
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO workflows (repo_id, name, description, created_at)
		VALUES (?, ?, ?, ?)
	`, repoID, trimmedName, strings.TrimSpace(description), nowStr)
	if err != nil {
		_ = tx.Rollback()
		if isUniqueConstraintErr(err) {
			return nil, fmt.Errorf("%w: %q", ErrWorkflowExists, trimmedName)
		}
		return nil, fmt.Errorf("insert workflow: %w", err)
	}
	wfID, err := res.LastInsertId()
	if err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("read workflow id: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO workflow_commands (workflow_id, command_id, position)
		VALUES (?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("prepare workflow_commands insert: %w", err)
	}
	defer stmt.Close()

	for i, cid := range commandIDs {
		if _, err := stmt.ExecContext(ctx, wfID, cid, i+1); err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("insert workflow command position %d: %w", i+1, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create workflow tx: %w", err)
	}

	return &WorkflowDetail{
		Workflow: Workflow{
			ID:          wfID,
			RepoID:      repoID,
			Name:        trimmedName,
			Description: strings.TrimSpace(description),
			CreatedAt:   parseTime(nowStr),
		},
		Commands: cmds,
	}, nil
}

// ListWorkflows returns all named workflows and their ordered commands strictly for repoID.
func (s *SQLiteStore) ListWorkflows(ctx context.Context, repoID int64) ([]WorkflowDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, repo_id, name, description, created_at
		FROM workflows
		WHERE repo_id = ?
		ORDER BY name ASC
	`, repoID)
	if err != nil {
		return nil, fmt.Errorf("list workflows: %w", err)
	}
	var headers []Workflow
	for rows.Next() {
		var w Workflow
		var createdStr string
		if err := rows.Scan(&w.ID, &w.RepoID, &w.Name, &w.Description, &createdStr); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan workflow: %w", err)
		}
		w.CreatedAt = parseTime(createdStr)
		headers = append(headers, w)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]WorkflowDetail, 0, len(headers))
	for _, w := range headers {
		cmds, err := s.loadWorkflowCommandsLocked(ctx, w.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, WorkflowDetail{Workflow: w, Commands: cmds})
	}
	return out, nil
}

// GetWorkflowByName loads a single named workflow strictly scoped to repoID.
func (s *SQLiteStore) GetWorkflowByName(ctx context.Context, repoID int64, name string) (*WorkflowDetail, error) {
	trimmed := strings.TrimSpace(name)
	s.mu.Lock()
	defer s.mu.Unlock()

	var w Workflow
	var createdStr string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, repo_id, name, description, created_at
		FROM workflows
		WHERE repo_id = ? AND name = ?
	`, repoID, trimmed).Scan(&w.ID, &w.RepoID, &w.Name, &w.Description, &createdStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: workflow %q", ErrNotFound, trimmed)
		}
		return nil, fmt.Errorf("get workflow %q: %w", trimmed, err)
	}
	w.CreatedAt = parseTime(createdStr)

	cmds, err := s.loadWorkflowCommandsLocked(ctx, w.ID)
	if err != nil {
		return nil, err
	}
	return &WorkflowDetail{Workflow: w, Commands: cmds}, nil
}

// RenameWorkflow renames an existing workflow strictly within repoID.
func (s *SQLiteStore) RenameWorkflow(ctx context.Context, repoID int64, oldName, newName string) (*Workflow, error) {
	from := strings.TrimSpace(oldName)
	to := strings.TrimSpace(newName)
	if from == "" || to == "" {
		return nil, fmt.Errorf("old and new workflow names must not be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.ExecContext(ctx, `
		UPDATE workflows SET name = ? WHERE repo_id = ? AND name = ?
	`, to, repoID, from)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return nil, fmt.Errorf("%w: %q", ErrWorkflowExists, to)
		}
		return nil, fmt.Errorf("rename workflow: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("read rename rows affected: %w", err)
	}
	if affected == 0 {
		return nil, fmt.Errorf("%w: workflow %q", ErrNotFound, from)
	}

	var w Workflow
	var createdStr string
	if err := s.db.QueryRowContext(ctx, `
		SELECT id, repo_id, name, description, created_at
		FROM workflows
		WHERE repo_id = ? AND name = ?
	`, repoID, to).Scan(&w.ID, &w.RepoID, &w.Name, &w.Description, &createdStr); err != nil {
		return nil, fmt.Errorf("read renamed workflow: %w", err)
	}
	w.CreatedAt = parseTime(createdStr)
	return &w, nil
}

// DeleteWorkflow removes a named workflow strictly within repoID.
// Underlying command history is preserved.
func (s *SQLiteStore) DeleteWorkflow(ctx context.Context, repoID int64, name string) error {
	trimmed := strings.TrimSpace(name)
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.ExecContext(ctx, `
		DELETE FROM workflows WHERE repo_id = ? AND name = ?
	`, repoID, trimmed)
	if err != nil {
		return fmt.Errorf("delete workflow %q: %w", trimmed, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("read delete rows affected: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: workflow %q", ErrNotFound, trimmed)
	}
	return nil
}

func (s *SQLiteStore) loadWorkflowCommandsLocked(ctx context.Context, workflowID int64) ([]Command, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.repo_id, c.command, c.cwd, c.branch, c.exit_code, c.timestamp, c.session_id, c.duration_ms, c.source
		FROM workflow_commands wc
		JOIN commands c ON c.id = wc.command_id
		WHERE wc.workflow_id = ?
		ORDER BY wc.position ASC
	`, workflowID)
	if err != nil {
		return nil, fmt.Errorf("load workflow commands: %w", err)
	}
	defer rows.Close()
	return scanCommandRows(rows)
}

func splitIntoRuns(cmds []Command, maxGap time.Duration, successOnly bool) [][]Command {
	var runs [][]Command
	var cur []Command

	flush := func() {
		if len(cur) > 0 {
			runs = append(runs, cur)
			cur = nil
		}
	}

	for _, c := range cmds {
		if successOnly && c.ExitCode != 0 {
			flush()
			continue
		}
		if len(cur) > 0 {
			prev := cur[len(cur)-1]
			if prev.SessionID != "" && c.SessionID != "" && prev.SessionID != c.SessionID {
				flush()
			} else if !prev.Timestamp.IsZero() && !c.Timestamp.IsZero() && c.Timestamp.Sub(prev.Timestamp) > maxGap {
				flush()
			}
		}
		cur = append(cur, c)
	}
	flush()
	return runs
}

func normalizeCommandForMatch(cmd string) string {
	lines := strings.Split(strings.ReplaceAll(cmd, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			out = append(out, strings.Join(fields, " "))
		}
	}
	return strings.ToLower(strings.Join(out, "\n"))
}

func allIdentical(seq []string) bool {
	if len(seq) <= 1 {
		return true
	}
	first := seq[0]
	for _, s := range seq[1:] {
		if s != first {
			return false
		}
	}
	return true
}

func isContiguousSubsequence(sub, full []string) bool {
	if len(sub) > len(full) {
		return false
	}
	for i := 0; i+len(sub) <= len(full); i++ {
		match := true
		for j := range sub {
			if sub[j] != full[i+j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func classifyWorkflowCategory(commands []string) string {
	joined := strings.ToLower(strings.Join(commands, " "))
	hasTest := strings.Contains(joined, "test") || strings.Contains(joined, "pytest") || strings.Contains(joined, "ctest")
	hasBuild := strings.Contains(joined, "build") || strings.Contains(joined, "compile") || strings.Contains(joined, "cmake")
	hasRelease := strings.Contains(joined, "release") || strings.Contains(joined, "tag") || strings.Contains(joined, "publish")
	hasDocker := strings.Contains(joined, "docker") || strings.Contains(joined, "compose")
	hasLint := strings.Contains(joined, "vet") || strings.Contains(joined, "lint") || strings.Contains(joined, "gofmt")
	hasGit := strings.Contains(joined, "git ")

	switch {
	case hasRelease || (hasTest && hasBuild):
		return "RELEASE"
	case hasTest:
		return "TEST"
	case hasBuild:
		return "BUILD"
	case hasDocker:
		return "DOCKER"
	case hasLint:
		return "LINT"
	case hasGit:
		return "GIT"
	default:
		return "WORKFLOW"
	}
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint")
}
