package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultPauseFileName stores RepoMemory's own pause state separately from
// AutoGit's runner pause state (.git/autogit/paused.json).
const DefaultPauseFileName = "memory.paused.json"

// PauseState describes an active pause on RepoMemory command capture.
type PauseState struct {
	PausedAt time.Time `json:"paused_at"`
	Until    time.Time `json:"until,omitempty"`
	Reason   string    `json:"reason,omitempty"`
}

// DefaultPauseFilePath returns $AUTOGIT_HOME/memory.paused.json when AUTOGIT_HOME
// is set, otherwise ~/.autogit/memory.paused.json.
func DefaultPauseFilePath() (string, error) {
	if home := strings.TrimSpace(os.Getenv("AUTOGIT_HOME")); home != "" {
		return filepath.Clean(filepath.Join(home, DefaultPauseFileName)), nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	return filepath.Clean(filepath.Join(userHome, ".autogit", DefaultPauseFileName)), nil
}

// WritePauseState persists a pause sentinel. A duration <= 0 pauses indefinitely.
func WritePauseState(path string, dur time.Duration, reason string) error {
	now := time.Now().UTC()
	st := PauseState{
		PausedAt: now,
		Reason:   strings.TrimSpace(reason),
	}
	if dur > 0 {
		st.Until = now.Add(dur)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create pause directory: %w", err)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal memory pause state: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write memory pause file %q: %w", path, err)
	}
	return nil
}

// ReadPauseState reads the current pause state. Expired timed pauses are removed
// automatically and reported as not paused.
func ReadPauseState(path string) (*PauseState, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var st PauseState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, false
	}
	if !st.Until.IsZero() && time.Now().UTC().After(st.Until) {
		_ = os.Remove(path)
		return nil, false
	}
	return &st, true
}

// ClearPauseState removes the pause sentinel if present.
func ClearPauseState(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("clear memory pause file %q: %w", path, err)
	}
	return nil
}
