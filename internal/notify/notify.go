package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"autogit/internal/config"
)

// EventKind identifies the type of AutoGit notification event.
type EventKind string

const (
	EventPushFailed EventKind = "push_failed"
	EventPaused     EventKind = "paused"
	EventCommit     EventKind = "commit"
	EventError      EventKind = "error"
)

const defaultNotifyTimeout = 5 * time.Second

// Event carries structured metadata for a notification.
type Event struct {
	Kind      EventKind `json:"event"`
	Title     string    `json:"title"`
	Message   string    `json:"message"`
	RepoRoot  string    `json:"repo"`
	Timestamp time.Time `json:"timestamp"`
}

// Notifier delivers an AutoGit event notification.
type Notifier interface {
	Notify(ctx context.Context, ev Event) error
}

// NoopNotifier discards all events.
type NoopNotifier struct{}

// Notify implements Notifier as a no-op.
func (NoopNotifier) Notify(context.Context, Event) error { return nil }

// MultiNotifier filters events by OnEvents and dispatches to all configured notifiers.
// Delivery errors are reported via OnError so Git operations are never interrupted.
type MultiNotifier struct {
	Notifiers []Notifier
	OnEvents  map[EventKind]bool
	OnError   func(error)
	Timeout   time.Duration
}

// Notify dispatches ev to every inner notifier if ev.Kind is enabled.
func (m *MultiNotifier) Notify(ctx context.Context, ev Event) error {
	if m == nil || len(m.Notifiers) == 0 {
		return nil
	}
	if len(m.OnEvents) > 0 && !m.OnEvents[ev.Kind] {
		return nil
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	timeout := m.Timeout
	if timeout <= 0 {
		timeout = defaultNotifyTimeout
	}

	var firstErr error
	for _, n := range m.Notifiers {
		if n == nil {
			continue
		}
		nCtx, cancel := context.WithTimeout(ctx, timeout)
		err := n.Notify(nCtx, ev)
		cancel()
		if err != nil {
			if m.OnError != nil {
				m.OnError(err)
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// WebhookNotifier POSTs JSON event payloads to an HTTP/HTTPS endpoint.
type WebhookNotifier struct {
	URL    string
	Client *http.Client
}

// Notify sends ev as JSON via HTTP POST.
func (w *WebhookNotifier) Notify(ctx context.Context, ev Event) error {
	if strings.TrimSpace(w.URL) == "" {
		return nil
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("marshal webhook payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "AutoGit/0.2.0")

	client := w.Client
	if client == nil {
		client = &http.Client{Timeout: defaultNotifyTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("send webhook to %q: %w", w.URL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook %q returned HTTP %d", w.URL, resp.StatusCode)
	}
	return nil
}

// NewFromConfig builds a Notifier matching cfg. Returns NoopNotifier if neither desktop nor webhook is enabled.
func NewFromConfig(cfg config.NotificationConfig, onErr func(error)) Notifier {
	var notifiers []Notifier
	if cfg.Desktop {
		notifiers = append(notifiers, &DesktopNotifier{})
	}
	if url := strings.TrimSpace(cfg.WebhookURL); url != "" {
		notifiers = append(notifiers, &WebhookNotifier{URL: url})
	}
	if len(notifiers) == 0 {
		return NoopNotifier{}
	}

	allowed := make(map[EventKind]bool)
	events := cfg.OnEvents
	if len(events) == 0 {
		events = []string{string(EventPushFailed), string(EventPaused)}
	}
	for _, ev := range events {
		ev = strings.ToLower(strings.TrimSpace(ev))
		if ev != "" {
			allowed[EventKind(ev)] = true
		}
	}

	return &MultiNotifier{
		Notifiers: notifiers,
		OnEvents:  allowed,
		OnError:   onErr,
		Timeout:   defaultNotifyTimeout,
	}
}
