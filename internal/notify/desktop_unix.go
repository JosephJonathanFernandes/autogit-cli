//go:build !windows

package notify

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// DesktopNotifier shows native desktop notifications on macOS (osascript) and Linux (notify-send).
type DesktopNotifier struct{}

// Notify sends a desktop notification when the platform utility is available.
func (d *DesktopNotifier) Notify(ctx context.Context, ev Event) error {
	title := strings.ReplaceAll(ev.Title, `"`, `'`)
	msg := strings.ReplaceAll(ev.Message, `"`, `'`)

	switch runtime.GOOS {
	case "darwin":
		script := fmt.Sprintf(`display notification "%s" with title "%s"`, msg, title)
		cmd := exec.CommandContext(ctx, "osascript", "-e", script)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("osascript notification failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		if _, err := exec.LookPath("notify-send"); err != nil {
			return fmt.Errorf("notify-send not installed: %w", err)
		}
		cmd := exec.CommandContext(ctx, "notify-send", ev.Title, ev.Message)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("notify-send failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
}
