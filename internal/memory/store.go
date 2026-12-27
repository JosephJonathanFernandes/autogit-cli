package memory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultDBFileName is the filename of the central RepoMemory SQLite database.
	DefaultDBFileName = "memory.db"
	// DefaultDuplicateWindowSeconds defines how close identical captures in the
	// same session must be to be treated as duplicates.
	DefaultDuplicateWindowSeconds = 2
)

var (
	// ErrNotInGitRepo is returned when a command directory is not inside a Git repository.
	ErrNotInGitRepo = errors.New("directory is not inside a Git repository")
	// ErrMemoryDisabled is returned when RepoMemory is disabled in configuration.
	ErrMemoryDisabled = errors.New("RepoMemory is disabled")
	// ErrNotFound is returned when a requested repository, session, or command does not exist.
	ErrNotFound = errors.New("record not found")
	// ErrEmptyCommand is returned when attempting to ingest an empty command string.
	ErrEmptyCommand = errors.New("command must not be empty")
	// ErrTargetPathExists is returned when relocating a repository onto a canonical path already tracked by another record.
	ErrTargetPathExists = errors.New("target canonical path is already tracked by another repository")
)

// DefaultDBPath returns AUTOGIT_HOME/memory.db when AUTOGIT_HOME is set,
// otherwise ~/.autogit/memory.db.
func DefaultDBPath() (string, error) {
	if home := strings.TrimSpace(os.Getenv("AUTOGIT_HOME")); home != "" {
		return filepath.Clean(filepath.Join(home, DefaultDBFileName)), nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	return filepath.Clean(filepath.Join(userHome, ".autogit", DefaultDBFileName)), nil
}

// ResolveDBPath returns the cleaned configuredPath if non-empty, otherwise DefaultDBPath().
func ResolveDBPath(configuredPath string) (string, error) {
	trimmed := strings.TrimSpace(configuredPath)
	if trimmed != "" {
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return "", fmt.Errorf("resolve memory db path %q: %w", configuredPath, err)
		}
		return filepath.Clean(abs), nil
	}
	return DefaultDBPath()
}
