package git

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// AutoGitIgnoreFile is the optional AutoGit-specific ignore file name.
const AutoGitIgnoreFile = ".autogitignore"

// LoadAutoGitIgnore reads patterns from .autogitignore inside dir.
// Blank lines and lines starting with '#' are skipped.
// If the file does not exist, it returns nil, nil.
func LoadAutoGitIgnore(dir string) ([]string, error) {
	path := filepath.Join(dir, AutoGitIgnoreFile)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", AutoGitIgnoreFile, err)
	}
	defer f.Close()

	var patterns []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns = append(patterns, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan %s: %w", AutoGitIgnoreFile, err)
	}
	return patterns, nil
}

// MergeIgnorePatterns returns a deduplicated slice combining base and extra ignore patterns.
func MergeIgnorePatterns(base, extra []string) []string {
	seen := make(map[string]struct{}, len(base)+len(extra))
	merged := make([]string, 0, len(base)+len(extra))
	add := func(list []string) {
		for _, p := range list {
			trimmed := strings.TrimSpace(p)
			if trimmed == "" {
				continue
			}
			key := strings.ToLower(filepath.ToSlash(trimmed))
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			merged = append(merged, trimmed)
		}
	}
	add(base)
	add(extra)
	return merged
}

// AppendAutoGitIgnore appends new deduplicated patterns to .autogitignore inside dir,
// creating the file if it does not exist. It returns the patterns actually added.
func AppendAutoGitIgnore(dir string, patterns []string) ([]string, error) {
	existing, err := LoadAutoGitIgnore(dir)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(existing))
	for _, p := range existing {
		seen[strings.ToLower(filepath.ToSlash(strings.TrimSpace(p)))] = struct{}{}
	}

	var added []string
	for _, raw := range patterns {
		p := strings.TrimSpace(raw)
		if p == "" || strings.HasPrefix(p, "#") {
			continue
		}
		key := strings.ToLower(filepath.ToSlash(p))
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		added = append(added, p)
	}
	if len(added) == 0 {
		return nil, nil
	}

	path := filepath.Join(dir, AutoGitIgnoreFile)
	needsLeadingNewline := false
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 && data[len(data)-1] != '\n' {
		needsLeadingNewline = true
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", AutoGitIgnoreFile, err)
	}
	defer f.Close()

	var b strings.Builder
	if needsLeadingNewline {
		b.WriteByte('\n')
	}
	for _, p := range added {
		b.WriteString(p)
		b.WriteByte('\n')
	}
	if _, err := f.WriteString(b.String()); err != nil {
		return nil, fmt.Errorf("write %s: %w", AutoGitIgnoreFile, err)
	}
	return added, nil
}
