package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrAlreadyRunning is returned when another AutoGit watcher process holds the PID lock.
var ErrAlreadyRunning = errors.New("autogit is already running for this repository")

// StateDir returns `.git/autogit` inside the given gitDir.
// Storing runtime state inside `.git/` avoids polluting the working tree or triggering watcher loops.
func StateDir(gitDir string) string {
	return filepath.Join(gitDir, "autogit")
}

// LogFilePath returns the default AutoGit log path inside `.git/autogit`.
func LogFilePath(gitDir string) string {
	return filepath.Join(StateDir(gitDir), "autogit.log")
}

// PIDFilePath returns the runner PID file path inside `.git/autogit`.
func PIDFilePath(gitDir string) string {
	return filepath.Join(StateDir(gitDir), "runner.pid")
}

// StopFilePath returns the emergency/graceful stop sentinel path inside `.git/autogit`.
func StopFilePath(gitDir string) string {
	return filepath.Join(StateDir(gitDir), "stop")
}

// ReadRunningPID returns the active runner PID and true if a live watcher is registered.
// Stale PID files are ignored (and reported as not running).
func ReadRunningPID(gitDir string) (int, bool) {
	data, err := os.ReadFile(PIDFilePath(gitDir))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	if !isProcessAlive(pid) {
		return pid, false
	}
	return pid, true
}

// AcquirePIDLock writes the current process PID into `.git/autogit/runner.pid`.
// It refuses if another live process already holds the lock.
func AcquirePIDLock(gitDir string) error {
	dir := StateDir(gitDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create autogit state dir: %w", err)
	}
	pidPath := PIDFilePath(gitDir)

	if pid, alive := ReadRunningPID(gitDir); alive && pid != os.Getpid() {
		return fmt.Errorf("%w (pid %d)", ErrAlreadyRunning, pid)
	}

	// Clear any leftover stop sentinel from an earlier run.
	_ = os.Remove(StopFilePath(gitDir))

	content := fmt.Sprintf("%d\n", os.Getpid())
	if err := os.WriteFile(pidPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write pid file %q: %w", pidPath, err)
	}
	return nil
}

// ReleasePIDLock removes the PID file if owned by the current process and removes any stop sentinel.
func ReleasePIDLock(gitDir string) {
	pidPath := PIDFilePath(gitDir)
	data, err := os.ReadFile(pidPath)
	if err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid == os.Getpid() {
			_ = os.Remove(pidPath)
		}
	}
	_ = os.Remove(StopFilePath(gitDir))
}

// RequestStop writes the stop sentinel file to signal a running watcher to exit cleanly.
func RequestStop(gitDir string) error {
	dir := StateDir(gitDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create autogit state dir: %w", err)
	}
	if err := os.WriteFile(StopFilePath(gitDir), []byte("stop\n"), 0o644); err != nil {
		return fmt.Errorf("write stop file: %w", err)
	}
	return nil
}

// StopRequested reports whether the stop sentinel file exists.
func StopRequested(gitDir string) bool {
	_, err := os.Stat(StopFilePath(gitDir))
	return err == nil
}
