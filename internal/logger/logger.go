package logger

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MaxLogBytes is the default log size threshold (5 MB) before rotating to `<log>.1`.
const MaxLogBytes int64 = 5 * 1024 * 1024

// ActivityStats summarizes recorded AutoGit events from a log file.
type ActivityStats struct {
	Commits          int
	Pushes           int
	PushFailures     int
	Paused           int
	SkippedSensitive int
	Errors           int
	LastActivity     string
}

// Logger writes timestamped log entries to a log file (with automatic rotation)
// and optionally mirrors them to a console writer.
type Logger struct {
	mu       sync.Mutex
	file     *os.File
	console  io.Writer
	path     string
	size     int64
	MaxBytes int64
}

// New opens or creates a log file at path and mirrors output to console if non-nil.
func New(path string, console io.Writer) (*Logger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open log file %q: %w", path, err)
	}
	var sz int64
	if info, err := f.Stat(); err == nil {
		sz = info.Size()
	}
	return &Logger{
		file:     f,
		console:  console,
		path:     path,
		size:     sz,
		MaxBytes: MaxLogBytes,
	}, nil
}

// NewConsoleOnly returns a Logger that writes only to console without creating a log file.
func NewConsoleOnly(console io.Writer) *Logger {
	return &Logger{console: console, MaxBytes: MaxLogBytes}
}

// Path returns the log file path, if any.
func (l *Logger) Path() string {
	return l.path
}

// Info records an informational message.
func (l *Logger) Info(format string, args ...any) {
	l.log("INFO", format, args...)
}

// Warn records a warning message.
func (l *Logger) Warn(format string, args ...any) {
	l.log("WARN", format, args...)
}

// Error records an error message.
func (l *Logger) Error(format string, args ...any) {
	l.log("ERROR", format, args...)
}

func (l *Logger) log(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	line := fmt.Sprintf("%s [%s] %s\n", time.Now().Format(time.RFC3339), level, strings.TrimRight(msg, "\r\n"))

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		maxBytes := l.MaxBytes
		if maxBytes <= 0 {
			maxBytes = MaxLogBytes
		}
		if l.size > 0 && l.size+int64(len(line)) > maxBytes {
			l.rotateLocked()
		}
		if n, err := l.file.WriteString(line); err == nil {
			l.size += int64(n)
		}
	}
	if l.console != nil {
		_, _ = io.WriteString(l.console, line)
	}
}

func (l *Logger) rotateLocked() {
	_ = l.file.Close()
	l.file = nil
	l.size = 0

	backup := l.path + ".1"
	_ = os.Remove(backup)
	_ = os.Rename(l.path, backup)

	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		l.file = f
	}
}

// Close closes the underlying log file, if open.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

// ReadRecent returns up to the last maxLines non-empty lines from logPath.
// If the log file does not exist, it returns an empty slice and nil error.
func ReadRecent(logPath string, maxLines int) ([]string, error) {
	if maxLines <= 0 {
		maxLines = 50
	}
	f, err := os.Open(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open log file %q: %w", logPath, err)
	}
	defer f.Close()

	var lines []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read log file %q: %w", logPath, err)
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}

// ComputeStats parses logPath (and rotated `<log>.1` if present) and counts key AutoGit events.
func ComputeStats(logPath string) (ActivityStats, error) {
	var stats ActivityStats
	paths := []string{logPath + ".1", logPath}

	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return stats, fmt.Errorf("open log file %q: %w", p, err)
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			stats.LastActivity = line
			switch {
			case strings.Contains(line, "[INFO] committed "):
				stats.Commits++
			case strings.Contains(line, "[INFO] pushed "):
				stats.Pushes++
			case strings.Contains(line, "[ERROR] push to ") || strings.Contains(line, "[ERROR] cannot push commit"):
				stats.PushFailures++
			case strings.Contains(line, "[WARN] ") && strings.Contains(line, "pausing automatic commit"):
				stats.Paused++
			case strings.Contains(line, "[WARN] skipped sensitive file"):
				stats.SkippedSensitive++
			}
			if strings.Contains(line, " [ERROR] ") {
				stats.Errors++
			}
		}
		err = scanner.Err()
		_ = f.Close()
		if err != nil {
			return stats, fmt.Errorf("read log file %q: %w", p, err)
		}
	}
	return stats, nil
}
