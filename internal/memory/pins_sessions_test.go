package memory

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestCommandPinsCRUDAndIsolation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "repo-a"), "")
	repoB := initTestRepo(t, filepath.Join(base, "repo-b"), "")
	now := time.Now().UTC()

	cA, err := Ingest(ctx, store, IngestInput{Command: "go test ./...", Cwd: repoA, SessionID: "s1", Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	cB, err := Ingest(ctx, store, IngestInput{Command: "pytest", Cwd: repoB, SessionID: "s1", Timestamp: now.Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}

	// Cross-repo pin must be rejected.
	if _, err := store.PinCommand(ctx, cA.Repository.ID, cB.Command.ID, "stolen", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-repo pin, got %v", err)
	}

	pin, err := store.PinCommand(ctx, cA.Repository.ID, cA.Command.ID, "test", "run unit suite")
	if err != nil || pin.Label != "test" || pin.Note != "run unit suite" {
		t.Fatalf("PinCommand failed: %+v err=%v", pin, err)
	}

	// Re-pinning updates label/note cleanly.
	updated, err := store.PinCommand(ctx, cA.Repository.ID, cA.Command.ID, "verify", "updated note")
	if err != nil || updated.Label != "verify" || updated.Note != "updated note" {
		t.Fatalf("PinCommand upsert failed: %+v err=%v", updated, err)
	}

	pinsA, err := store.ListPinnedCommands(ctx, cA.Repository.ID)
	if err != nil || len(pinsA) != 1 || pinsA[0].Label != "verify" {
		t.Fatalf("unexpected pins in repoA: %+v err=%v", pinsA, err)
	}
	pinsB, err := store.ListPinnedCommands(ctx, cB.Repository.ID)
	if err != nil || len(pinsB) != 0 {
		t.Fatalf("expected 0 pins in repoB, got %+v err=%v", pinsB, err)
	}

	if err := store.UnpinCommand(ctx, cA.Repository.ID, cA.Command.ID); err != nil {
		t.Fatalf("UnpinCommand failed: %v", err)
	}
	if err := store.UnpinCommand(ctx, cA.Repository.ID, cA.Command.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second unpin, got %v", err)
	}
}

func TestListSessionsAndSessionFilter(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "repo-a"), "")
	repoB := initTestRepo(t, filepath.Join(base, "repo-b"), "")
	now := time.Now().UTC()

	var idA int64
	for i, spec := range []struct {
		dir  string
		cmd  string
		sess string
		ec   int
	}{
		{repoA, "go test ./...", "shared-sess", 0},
		{repoA, "go vet ./...", "shared-sess", 1},
		{repoA, "go build ./...", "sess-two", 0},
		{repoB, "python app.py", "shared-sess", 0},
	} {
		res, err := Ingest(ctx, store, IngestInput{
			Command:   spec.cmd,
			Cwd:       spec.dir,
			SessionID: spec.sess,
			Shell:     "pwsh",
			ExitCode:  spec.ec,
			Timestamp: now.Add(time.Duration(i) * 5 * time.Second),
		})
		if err != nil {
			t.Fatal(err)
		}
		if spec.dir == repoA {
			idA = res.Repository.ID
		}
	}

	sessions, err := store.ListSessions(ctx, idA, 10)
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions in repoA, got %+v", sessions)
	}
	if sessions[0].SessionID != "sess-two" || sessions[0].CommandCount != 1 {
		t.Fatalf("expected most recent session first, got %+v", sessions[0])
	}
	if sessions[1].SessionID != "shared-sess" || sessions[1].CommandCount != 2 || sessions[1].SuccessCount != 1 || sessions[1].FailureCount != 1 {
		t.Fatalf("unexpected shared-sess counts in repoA: %+v", sessions[1])
	}

	filtered, err := store.RecentCommands(ctx, idA, ListOptions{Limit: 10, SessionID: "shared-sess"})
	if err != nil || len(filtered) != 2 {
		t.Fatalf("expected 2 commands for shared-sess in repoA, got %+v err=%v", filtered, err)
	}
}
