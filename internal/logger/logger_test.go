package logger

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoggerWritesAndReadsRecent(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "autogit", "autogit.log")
	var console bytes.Buffer

	lg, err := New(logPath, &console)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	lg.Info("started watcher")
	lg.Warn("skipped .env")
	lg.Error("push failed: %s", "network")
	if err := lg.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}

	if !strings.Contains(console.String(), "[INFO] started watcher") {
		t.Fatalf("console missing INFO entry: %s", console.String())
	}

	lines, err := ReadRecent(logPath, 2)
	if err != nil {
		t.Fatalf("ReadRecent() failed: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("expected 2 recent lines, got %d: %v", len(lines), lines)
	}
	if !strings.Contains(lines[0], "[WARN] skipped .env") {
		t.Fatalf("unexpected line[0]: %s", lines[0])
	}
	if !strings.Contains(lines[1], "[ERROR] push failed: network") {
		t.Fatalf("unexpected line[1]: %s", lines[1])
	}
}

func TestReadRecentMissingFile(t *testing.T) {
	lines, err := ReadRecent(filepath.Join(t.TempDir(), "missing.log"), 10)
	if err != nil {
		t.Fatalf("expected nil error for missing file, got %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("expected empty lines, got %v", lines)
	}
}

func TestLogRotationAndComputeStats(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "autogit.log")
	lg, err := New(logPath, nil)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	lg.MaxBytes = 300

	lg.Info("committed abc1234: feat: add app.go")
	lg.Info("pushed abc1234 to origin/main")
	lg.Warn("skipped sensitive file (never auto-staged): .env")
	lg.Warn("branch \"main\" is protected; pausing automatic commit")
	lg.Error("push to origin/main failed (local commit abc1234 preserved): network")
	if err := lg.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("expected rotated backup log %s.1 to exist: %v", logPath, err)
	}

	stats, err := ComputeStats(logPath)
	if err != nil {
		t.Fatalf("ComputeStats failed: %v", err)
	}
	if stats.Commits != 1 || stats.Pushes != 1 || stats.PushFailures != 1 ||
		stats.Paused != 1 || stats.SkippedSensitive != 1 || stats.Errors != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.LastActivity == "" {
		t.Fatal("expected non-empty LastActivity")
	}
}
