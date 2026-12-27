package git

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"autogit/internal/message"
)

// ErrNothingToCommit is returned when Commit is called with an empty index.
var ErrNothingToCommit = errors.New("nothing staged to commit")

// PreviewDiffSummary builds a DiffSummary from previewed eligible paths without modifying the index.
func (r *Repository) PreviewDiffSummary(ctx context.Context, paths []string, changes map[string]FileChange, prefix string) message.DiffSummary {
	if len(paths) == 0 {
		return message.DiffSummary{Prefix: prefix}
	}

	stats := make(map[string]lineStat)
	if numOut, _, err := r.run(ctx, "diff", "--numstat", "-z"); err == nil && numOut != "" {
		stats = parseNumstat(numOut)
	}

	files := make([]message.ChangedFile, 0, len(paths))
	for _, p := range paths {
		status := "M"
		orig := ""
		if ch, ok := changes[p]; ok {
			orig = ch.OrigPath
			switch {
			case ch.IndexStatus == '?' && ch.WorkTreeStatus == '?':
				status = "A"
			case ch.WorkTreeStatus == 'D':
				status = "D"
			case ch.IndexStatus == 'R':
				status = "R"
			default:
				status = "M"
			}
		}
		st := stats[p]
		files = append(files, message.ChangedFile{
			Path:       p,
			OrigPath:   orig,
			Status:     status,
			Insertions: st.insertions,
			Deletions:  st.deletions,
		})
	}

	return message.DiffSummary{
		Files:  files,
		Prefix: prefix,
	}
}

// StagedDiffSummary collects changed file names, statuses, and line counts from the Git index.
func (r *Repository) StagedDiffSummary(ctx context.Context, prefix string) (message.DiffSummary, error) {
	statusOut, stderr, err := r.run(ctx, "diff", "--cached", "--name-status", "-z")
	if err != nil {
		return message.DiffSummary{}, fmt.Errorf("git diff --cached --name-status: %w (%s)", err, strings.TrimSpace(stderr))
	}

	files := parseNameStatus(statusOut)
	if len(files) == 0 {
		return message.DiffSummary{Prefix: prefix}, nil
	}

	numOut, _, err := r.run(ctx, "diff", "--cached", "--numstat", "-z")
	if err == nil && numOut != "" {
		stats := parseNumstat(numOut)
		for i := range files {
			if st, ok := stats[files[i].Path]; ok {
				files[i].Insertions = st.insertions
				files[i].Deletions = st.deletions
			}
		}
	}

	return message.DiffSummary{
		Files:  files,
		Prefix: prefix,
	}, nil
}

// HasStagedDiff reports whether the index differs from HEAD (or is non-empty for unborn HEAD).
func (r *Repository) HasStagedDiff(ctx context.Context) (bool, error) {
	_, stderr, err := r.run(ctx, "diff", "--cached", "--quiet")
	if err == nil {
		return false, nil
	}
	// Exit code 1 means there are staged differences; stderr is empty.
	if strings.TrimSpace(stderr) == "" {
		return true, nil
	}
	return false, fmt.Errorf("check staged diff: %w (%s)", err, strings.TrimSpace(stderr))
}

// Commit creates a commit containing the currently staged changes and returns the short hash.
// It refuses to create empty commits.
func (r *Repository) Commit(ctx context.Context, msg string) (string, error) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return "", errors.New("commit message must not be empty")
	}

	hasDiff, err := r.HasStagedDiff(ctx)
	if err != nil {
		return "", err
	}
	if !hasDiff {
		return "", ErrNothingToCommit
	}

	_, stderr, err := r.run(ctx, "commit", "-m", msg)
	if err != nil {
		return "", fmt.Errorf("git commit failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	hashOut, _, err := r.run(ctx, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", fmt.Errorf("read commit hash: %w", err)
	}
	return strings.TrimSpace(hashOut), nil
}

func parseNameStatus(raw string) []message.ChangedFile {
	if raw == "" {
		return nil
	}
	tokens := strings.Split(raw, "\x00")
	var files []message.ChangedFile
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "" {
			continue
		}
		code := tok[:1]
		if code == "R" || code == "C" {
			if i+2 >= len(tokens) {
				break
			}
			orig := filepath.ToSlash(tokens[i+1])
			dst := filepath.ToSlash(tokens[i+2])
			i += 2
			files = append(files, message.ChangedFile{
				Path:     dst,
				OrigPath: orig,
				Status:   code,
			})
			continue
		}
		if i+1 >= len(tokens) {
			break
		}
		p := filepath.ToSlash(tokens[i+1])
		i++
		files = append(files, message.ChangedFile{
			Path:   p,
			Status: code,
		})
	}
	return files
}

type lineStat struct {
	insertions int
	deletions  int
}

func parseNumstat(raw string) map[string]lineStat {
	stats := make(map[string]lineStat)
	tokens := strings.Split(raw, "\x00")
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "" {
			continue
		}
		parts := strings.SplitN(tok, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		ins, _ := strconv.Atoi(parts[0])
		del, _ := strconv.Atoi(parts[1])
		p := parts[2]
		// For renames/copies under -z, path is empty and followed by origPath and newPath.
		if p == "" && i+2 < len(tokens) {
			p = tokens[i+2]
			i += 2
		}
		stats[filepath.ToSlash(p)] = lineStat{
			insertions: ins,
			deletions:  del,
		}
	}
	return stats
}
