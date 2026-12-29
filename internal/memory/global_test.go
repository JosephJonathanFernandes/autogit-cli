package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestGlobalSearchAndOverview(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "alpha"), "")
	repoB := initTestRepo(t, filepath.Join(base, "beta"), "")
	now := time.Now().UTC()

	for i, spec := range []struct {
		dir string
		cmd string
		ec  int
	}{
		{repoA, "docker compose up -d", 0},
		{repoA, "go test ./...", 0},
		{repoB, "docker build -t beta .", 1},
	} {
		if _, err := Ingest(ctx, store, IngestInput{
			Command:   spec.cmd,
			Cwd:       spec.dir,
			ExitCode:  spec.ec,
			Timestamp: now.Add(time.Duration(i) * 5 * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}

	matches, err := store.SearchAllRepositories(ctx, SearchOptions{Query: "docker", Limit: 10})
	if err != nil {
		t.Fatalf("SearchAllRepositories failed: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("expected 2 global docker matches, got %+v", matches)
	}
	if matches[0].RepoName != "beta" || matches[1].RepoName != "alpha" {
		t.Fatalf("expected newest match first (beta then alpha), got %+v", matches)
	}

	okOnly, err := store.SearchAllRepositories(ctx, SearchOptions{Query: "docker", SuccessOnly: true})
	if err != nil || len(okOnly) != 1 || okOnly[0].RepoName != "alpha" {
		t.Fatalf("expected 1 successful global match in alpha, got %+v (err=%v)", okOnly, err)
	}

	ov, err := store.Overview(ctx, 5)
	if err != nil {
		t.Fatalf("Overview failed: %v", err)
	}
	if ov.TotalRepos != 2 || ov.TotalCommands != 3 || ov.SuccessCount != 2 || ov.FailureCount != 1 {
		t.Fatalf("unexpected Overview: %+v", ov)
	}
	if len(ov.TopRepos) != 2 || ov.TopRepos[0].Repository.DisplayName != "alpha" || ov.TopRepos[0].CommandCount != 2 {
		t.Fatalf("unexpected TopRepos: %+v", ov.TopRepos)
	}
}
