package memory

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestDiscoverWorkflowsIsolationProximityAndFailures(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "autogit"), "")
	repoB := initTestRepo(t, filepath.Join(base, "other"), "")
	t0 := time.Now().UTC()

	ingestAt := func(dir, cmd, sess string, ec int, offset time.Duration) *IngestResult {
		t.Helper()
		res, err := Ingest(ctx, store, IngestInput{
			Command:   cmd,
			Cwd:       dir,
			SessionID: sess,
			ExitCode:  ec,
			Shell:     "pwsh",
			Timestamp: t0.Add(offset),
		})
		if err != nil {
			t.Fatalf("Ingest(%q) failed: %v", cmd, err)
		}
		return res
	}

	// Recurring RELEASE workflow (go test -> go vet -> go build) twice in repoA.
	rA := ingestAt(repoA, "go test ./...", "s1", 0, 0).Repository
	ingestAt(repoA, "go vet ./...", "s1", 0, 30*time.Second)
	ingestAt(repoA, "go build ./cmd/autogit", "s1", 0, 60*time.Second)

	ingestAt(repoA, "go test ./...", "s2", 0, 20*time.Minute)
	ingestAt(repoA, "go vet ./...", "s2", 0, 20*time.Minute+30*time.Second)
	ingestAt(repoA, "go build ./cmd/autogit", "s2", 0, 20*time.Minute+60*time.Second)

	// Sequence broken by a 30-minute gap must NOT count as a single run.
	ingestAt(repoA, "echo start", "s3", 0, 60*time.Minute)
	ingestAt(repoA, "echo end", "s3", 0, 95*time.Minute)
	ingestAt(repoA, "echo start", "s4", 0, 120*time.Minute)
	ingestAt(repoA, "echo end", "s4", 0, 155*time.Minute)

	// Sequence broken by a failed command must NOT count when SuccessOnly=true.
	ingestAt(repoA, "make clean", "s5", 0, 200*time.Minute)
	ingestAt(repoA, "make broken", "s5", 1, 200*time.Minute+10*time.Second)
	ingestAt(repoA, "make install", "s5", 0, 200*time.Minute+20*time.Second)

	// Unrelated workflow in repoB must NOT leak into repoA.
	rB := ingestAt(repoB, "pytest", "sb1", 0, 0).Repository
	ingestAt(repoB, "python app.py", "sb1", 0, 10*time.Second)
	ingestAt(repoB, "pytest", "sb2", 0, 20*time.Minute)
	ingestAt(repoB, "python app.py", "sb2", 0, 20*time.Minute+10*time.Second)

	wfsA, err := store.DiscoverWorkflows(ctx, rA.ID, DefaultDiscoverOptions())
	if err != nil {
		t.Fatalf("DiscoverWorkflows(A) failed: %v", err)
	}
	if len(wfsA) != 1 {
		t.Fatalf("expected 1 subsumed RELEASE workflow in repoA, got %d: %+v", len(wfsA), wfsA)
	}
	if wfsA[0].Category != "RELEASE" || wfsA[0].Occurrences != 2 || len(wfsA[0].Commands) != 3 {
		t.Fatalf("unexpected discovered workflow in repoA: %+v", wfsA[0])
	}

	wfsB, err := store.DiscoverWorkflows(ctx, rB.ID, DefaultDiscoverOptions())
	if err != nil {
		t.Fatalf("DiscoverWorkflows(B) failed: %v", err)
	}
	if len(wfsB) != 1 || wfsB[0].Category != "TEST" {
		t.Fatalf("unexpected discovered workflow in repoB: %+v", wfsB)
	}
}

func TestNamedWorkflowsCRUDAndIsolation(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "repo-a"), "")
	repoB := initTestRepo(t, filepath.Join(base, "repo-b"), "")
	now := time.Now().UTC()

	c1, err := Ingest(ctx, store, IngestInput{Command: "go test ./...", Cwd: repoA, Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := Ingest(ctx, store, IngestInput{Command: "go build ./cmd/autogit", Cwd: repoA, Timestamp: now.Add(5 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	cB, err := Ingest(ctx, store, IngestInput{Command: "pytest", Cwd: repoB, Timestamp: now.Add(10 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}

	idA := c1.Repository.ID
	idB := cB.Repository.ID

	// Reject referencing a command from another repository.
	if _, err := store.CreateWorkflow(ctx, idA, "bad-wf", "", []int64{c1.Command.ID, cB.Command.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-repo command ID, got %v", err)
	}

	// Create valid workflow.
	detail, err := store.CreateWorkflow(ctx, idA, "verify", "test and build", []int64{c1.Command.ID, c2.Command.ID})
	if err != nil {
		t.Fatalf("CreateWorkflow failed: %v", err)
	}
	if len(detail.Commands) != 2 || detail.Commands[0].ID != c1.Command.ID || detail.Commands[1].ID != c2.Command.ID {
		t.Fatalf("unexpected workflow commands: %+v", detail.Commands)
	}

	// Duplicate name in same repo fails with ErrWorkflowExists.
	if _, err := store.CreateWorkflow(ctx, idA, "verify", "", []int64{c1.Command.ID}); !errors.Is(err, ErrWorkflowExists) {
		t.Fatalf("expected ErrWorkflowExists, got %v", err)
	}

	// Cross-repo rename/delete/list stay isolated.
	listB, err := store.ListWorkflows(ctx, idB)
	if err != nil || len(listB) != 0 {
		t.Fatalf("expected 0 workflows in repoB, got %+v (err=%v)", listB, err)
	}
	if _, err := store.RenameWorkflow(ctx, idB, "verify", "stolen"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound renaming workflow from repoB, got %v", err)
	}
	if err := store.DeleteWorkflow(ctx, idB, "verify"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound deleting workflow from repoB, got %v", err)
	}

	// Rename and inspect in repoA.
	renamed, err := store.RenameWorkflow(ctx, idA, "verify", "release-check")
	if err != nil || renamed.Name != "release-check" {
		t.Fatalf("RenameWorkflow failed: %+v (err=%v)", renamed, err)
	}
	got, err := store.GetWorkflowByName(ctx, idA, "release-check")
	if err != nil || len(got.Commands) != 2 {
		t.Fatalf("GetWorkflowByName failed: %+v (err=%v)", got, err)
	}

	// Delete removes workflow while preserving command history.
	if err := store.DeleteWorkflow(ctx, idA, "release-check"); err != nil {
		t.Fatalf("DeleteWorkflow failed: %v", err)
	}
	if cnt, err := store.CountCommands(ctx, idA); err != nil || cnt != 2 {
		t.Fatalf("expected 2 commands preserved after workflow delete, got %d (err=%v)", cnt, err)
	}
}
