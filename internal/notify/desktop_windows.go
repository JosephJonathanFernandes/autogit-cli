//go:build windows

package notify

import (
	"context"
	"fmt"
	"html"
	"os/exec"
	"strings"
)

// DesktopNotifier shows native Windows toast notifications via PowerShell.
type DesktopNotifier struct{}

// Notify displays a Windows toast notification without opening a visible window.
func (d *DesktopNotifier) Notify(ctx context.Context, ev Event) error {
	title := html.EscapeString(strings.ReplaceAll(ev.Title, "\n", " "))
	msg := html.EscapeString(strings.ReplaceAll(ev.Message, "\n", " "))

	// Single-quoted PowerShell strings avoid variable/command expansion.
	psTitle := strings.ReplaceAll(title, "'", "''")
	psMsg := strings.ReplaceAll(msg, "'", "''")

	script := fmt.Sprintf(`[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
$template = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$nodes = $template.GetElementsByTagName('text')
$nodes.Item(0).AppendChild($template.CreateTextNode('%s')) > $null
$nodes.Item(1).AppendChild($template.CreateTextNode('%s')) > $null
$toast = [Windows.UI.Notifications.ToastNotification]::new($template)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('AutoGit').Show($toast)`, psTitle, psMsg)

	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("desktop notification failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
