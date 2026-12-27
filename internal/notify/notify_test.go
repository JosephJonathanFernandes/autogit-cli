package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"autogit/internal/config"
)

func TestWebhookNotifierPostsJSON(t *testing.T) {
	var got Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("expected application/json, got %q", ct)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	wn := &WebhookNotifier{URL: srv.URL}
	ev := Event{
		Kind:     EventPushFailed,
		Title:    "AutoGit Push Failed",
		Message:  "non-fast-forward",
		RepoRoot: "/repo",
	}
	if err := wn.Notify(context.Background(), ev); err != nil {
		t.Fatalf("Notify failed: %v", err)
	}
	if got.Kind != EventPushFailed || got.Title != ev.Title || got.RepoRoot != ev.RepoRoot {
		t.Fatalf("unexpected webhook payload: %+v", got)
	}
}

func TestWebhookNotifierReturnsErrorOnNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	wn := &WebhookNotifier{URL: srv.URL}
	if err := wn.Notify(context.Background(), Event{Kind: EventError, Title: "t"}); err == nil {
		t.Fatal("expected error for HTTP 500")
	}
}

type failingNotifier struct {
	err error
}

func (f failingNotifier) Notify(context.Context, Event) error { return f.err }

type recordingNotifier struct {
	events []Event
}

func (r *recordingNotifier) Notify(_ context.Context, ev Event) error {
	r.events = append(r.events, ev)
	return nil
}

func TestMultiNotifierFiltersEventsAndIsolatesErrors(t *testing.T) {
	rec := &recordingNotifier{}
	var capturedErr error
	mn := &MultiNotifier{
		Notifiers: []Notifier{
			failingNotifier{err: errors.New("boom")},
			rec,
		},
		OnEvents: map[EventKind]bool{
			EventPushFailed: true,
		},
		OnError: func(err error) { capturedErr = err },
	}

	// Filtered out.
	_ = mn.Notify(context.Background(), Event{Kind: EventCommit, Title: "commit"})
	if len(rec.events) != 0 {
		t.Fatalf("expected commit event filtered out, got %+v", rec.events)
	}

	// Allowed: error from failingNotifier is recorded, recordingNotifier still runs.
	_ = mn.Notify(context.Background(), Event{Kind: EventPushFailed, Title: "push failed"})
	if capturedErr == nil || capturedErr.Error() != "boom" {
		t.Fatalf("expected captured error 'boom', got %v", capturedErr)
	}
	if len(rec.events) != 1 || rec.events[0].Kind != EventPushFailed {
		t.Fatalf("expected recordingNotifier to receive EventPushFailed, got %+v", rec.events)
	}
}

func TestNewFromConfigDisabledReturnsNoop(t *testing.T) {
	n := NewFromConfig(config.NotificationConfig{}, nil)
	if _, ok := n.(NoopNotifier); !ok {
		t.Fatalf("expected NoopNotifier, got %T", n)
	}
}
