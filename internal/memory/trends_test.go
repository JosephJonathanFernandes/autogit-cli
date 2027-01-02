package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRepositoryTrends(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "repo-a"), "")
	repoB := initTestRepo(t, filepath.Join(base, "repo-b"), "")
	now := time.Now().UTC()

	var idA int64
	for i, spec := range []struct {
		dir string
		cmd string
		ec  int
		ts  time.Time
	}{
		{repoA, "go test ./...", 0, now},
		{repoA, "go vet ./...", 1, now.Add(-10 * time.Minute)},
		{repoA, "go test ./...", 0, now.AddDate(0, 0, -2)},
		{repoA, "go build ./...", 0, now.AddDate(0, 0, -30)}, // outside 14d window
		{repoB, "pytest", 0, now},
	} {
		res, err := Ingest(ctx, store, IngestInput{
			Command:   spec.cmd,
			Cwd:       spec.dir,
			ExitCode:  spec.ec,
			Timestamp: spec.ts.Add(time.Duration(i) * time.Second),
		})
		if err != nil {
			t.Fatal(err)
		}
		if spec.dir == repoA {
			idA = res.Repository.ID
		}
	}

	trends, err := store.RepositoryTrends(ctx, idA, 14)
	if err != nil {
		t.Fatalf("RepositoryTrends failed: %v", err)
	}
	if len(trends) != 2 {
		t.Fatalf("expected 2 active days within 14d, got %+v", trends)
	}
	if trends[0].TotalCommands != 2 || trends[0].SuccessCount != 1 || trends[0].FailureCount != 1 || trends[0].UniqueCommands != 2 {
		t.Fatalf("unexpected today trend: %+v", trends[0])
	}
}
