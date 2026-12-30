package memory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSinceFilterAndOrphanGC(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	liveRepo := initTestRepo(t, filepath.Join(base, "live-repo"), "")
	deadRepo := initTestRepo(t, filepath.Join(base, "dead-repo"), "")
	now := time.Now().UTC()

	resLive, err := Ingest(ctx, store, IngestInput{Command: "go test ./old", Cwd: liveRepo, Timestamp: now.AddDate(0, 0, -10)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Ingest(ctx, store, IngestInput{Command: "go test ./new", Cwd: liveRepo, Timestamp: now.Add(-1 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := Ingest(ctx, store, IngestInput{Command: "echo bye", Cwd: deadRepo, Timestamp: now}); err != nil {
		t.Fatal(err)
	}

	recent, err := store.RecentCommands(ctx, resLive.Repository.ID, ListOptions{Limit: 10, Since: now.Add(-24 * time.Hour)})
	if err != nil || len(recent) != 1 || recent[0].Command != "go test ./new" {
		t.Fatalf("expected only recent command within 24h, got %+v (err=%v)", recent, err)
	}

	searched, err := store.SearchCommands(ctx, resLive.Repository.ID, SearchOptions{Query: "test", Since: now.Add(-24 * time.Hour)})
	if err != nil || len(searched) != 1 || searched[0].Command != "go test ./new" {
		t.Fatalf("expected only recent search match within 24h, got %+v (err=%v)", searched, err)
	}

	// Remove deadRepo from disk and verify FindOrphanRepositories + DeleteRepositoryByID.
	makeTreeWritable(deadRepo)
	if err := os.RemoveAll(deadRepo); err != nil {
		t.Fatal(err)
	}
	orphans, err := store.FindOrphanRepositories(ctx)
	if err != nil || len(orphans) != 1 || orphans[0].Repository.DisplayName != "dead-repo" {
		t.Fatalf("expected 1 orphan repo (dead-repo), got %+v (err=%v)", orphans, err)
	}
	if _, err := store.DeleteRepositoryByID(ctx, orphans[0].Repository.ID); err != nil {
		t.Fatalf("DeleteRepositoryByID failed: %v", err)
	}
	orphansAfter, err := store.FindOrphanRepositories(ctx)
	if err != nil || len(orphansAfter) != 0 {
		t.Fatalf("expected 0 orphans after delete, got %+v (err=%v)", orphansAfter, err)
	}
}
