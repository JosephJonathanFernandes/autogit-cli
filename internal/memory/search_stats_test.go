package memory

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSearchCommandsIsolationAndFallback(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "autogit"), "")
	repoB := initTestRepo(t, filepath.Join(base, "cdag-sim"), "")
	now := time.Now().UTC()

	ingest := func(dir, cmd string, exitCode int, offset int) *IngestResult {
		t.Helper()
		res, err := Ingest(ctx, store, IngestInput{
			Command:   cmd,
			Cwd:       dir,
			ExitCode:  exitCode,
			SessionID: "sess-search",
			Shell:     "pwsh",
			Timestamp: now.Add(time.Duration(offset) * 5 * time.Second),
		})
		if err != nil {
			t.Fatalf("Ingest(%q) failed: %v", cmd, err)
		}
		return res
	}

	rA := ingest(repoA, "docker compose up -d", 0, 1).Repository
	ingest(repoA, "go build ./cmd/autogit", 0, 2)
	ingest(repoA, "go test ./...", 1, 3)
	rB := ingest(repoB, "docker build -t cdag .", 0, 4).Repository
	ingest(repoB, "ctest --test-dir build", 0, 5)

	// Word match stays strictly isolated to repoA.
	gotDockerA, err := store.SearchCommands(ctx, rA.ID, SearchOptions{Query: "docker"})
	if err != nil {
		t.Fatalf("SearchCommands(docker in A) failed: %v", err)
	}
	if len(gotDockerA) != 1 || gotDockerA[0].Command != "docker compose up -d" {
		t.Fatalf("unexpected docker results in A: %+v", gotDockerA)
	}

	// Punctuation/path substring falls back cleanly to LIKE.
	gotPath, err := store.SearchCommands(ctx, rA.ID, SearchOptions{Query: "./cmd/autogit"})
	if err != nil {
		t.Fatalf("SearchCommands(./cmd/autogit) failed: %v", err)
	}
	if len(gotPath) != 1 || gotPath[0].Command != "go build ./cmd/autogit" {
		t.Fatalf("unexpected path substring results: %+v", gotPath)
	}

	gotFlag, err := store.SearchCommands(ctx, rB.ID, SearchOptions{Query: "--test-dir"})
	if err != nil {
		t.Fatalf("SearchCommands(--test-dir) failed: %v", err)
	}
	if len(gotFlag) != 1 || gotFlag[0].Command != "ctest --test-dir build" {
		t.Fatalf("unexpected flag substring results: %+v", gotFlag)
	}

	// SuccessOnly filter excludes failed command.
	gotSuccess, err := store.SearchCommands(ctx, rA.ID, SearchOptions{Query: "go", SuccessOnly: true})
	if err != nil {
		t.Fatalf("SearchCommands(go, SuccessOnly) failed: %v", err)
	}
	if len(gotSuccess) != 1 || gotSuccess[0].Command != "go build ./cmd/autogit" {
		t.Fatalf("expected only successful go command, got %+v", gotSuccess)
	}

	// Special FTS5 characters (quotes/operators) must not error.
	if _, err := store.SearchCommands(ctx, rA.ID, SearchOptions{Query: `OR "AND" --`}); err != nil {
		t.Fatalf("expected special-char query to succeed cleanly, got %v", err)
	}
}

func TestResolveRepositoryUniqueAndAmbiguous(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	// Two separate repos sharing the same display name "app".
	app1 := initTestRepo(t, filepath.Join(base, "work", "app"), "")
	app2 := initTestRepo(t, filepath.Join(base, "personal", "app"), "")
	unique := initTestRepo(t, filepath.Join(base, "unique-svc"), "")

	now := time.Now().UTC()
	r1, err := Ingest(ctx, store, IngestInput{Command: "echo 1", Cwd: app1, Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Ingest(ctx, store, IngestInput{Command: "echo 2", Cwd: app2, Timestamp: now.Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	rU, err := Ingest(ctx, store, IngestInput{Command: "echo u", Cwd: unique, Timestamp: now.Add(2 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}

	// Unique display name resolves.
	gotU, err := store.ResolveRepository(ctx, "unique-svc")
	if err != nil || gotU.ID != rU.Repository.ID {
		t.Fatalf("expected unique-svc repo %d, got %+v (err=%v)", rU.Repository.ID, gotU, err)
	}

	// Canonical path resolves even when display name is ambiguous.
	got1, err := store.ResolveRepository(ctx, app1)
	if err != nil || got1.ID != r1.Repository.ID {
		t.Fatalf("expected app1 repo %d by path, got %+v (err=%v)", r1.Repository.ID, got1, err)
	}

	// Ambiguous display name must return an explicit error listing both paths.
	_, err = store.ResolveRepository(ctx, "app")
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguous repository error, got %v", err)
	}

	// Missing selector returns ErrNotFound.
	if _, err := store.ResolveRepository(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestTopStatsSummariesAndClear(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "repo-a"), "")
	repoB := initTestRepo(t, filepath.Join(base, "repo-b"), "")
	now := time.Now().UTC()

	var idA, idB int64
	for i, spec := range []struct {
		dir string
		cmd string
		ec  int
		dur int64
	}{
		{repoA, "go test ./...", 0, 100},
		{repoA, "go test ./...", 0, 200},
		{repoA, "go test ./...", 1, 300},
		{repoA, "go vet ./...", 0, 50},
		{repoB, "python app.py", 0, 400},
	} {
		res, err := Ingest(ctx, store, IngestInput{
			Command:    spec.cmd,
			Cwd:        spec.dir,
			ExitCode:   spec.ec,
			DurationMS: spec.dur,
			SessionID:  "sess-stats",
			Shell:      "pwsh",
			Timestamp:  now.Add(time.Duration(i) * 5 * time.Second),
		})
		if err != nil {
			t.Fatalf("Ingest failed: %v", err)
		}
		if spec.dir == repoA {
			idA = res.Repository.ID
		} else {
			idB = res.Repository.ID
		}
	}

	tops, err := store.TopCommands(ctx, idA, ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("TopCommands failed: %v", err)
	}
	if len(tops) != 2 || tops[0].Command != "go test ./..." || tops[0].Count != 3 || tops[0].SuccessCount != 2 || tops[0].FailureCount != 1 || tops[0].AvgDurationMS != 200 {
		t.Fatalf("unexpected TopCommands: %+v", tops)
	}

	stats, err := store.RepositoryStats(ctx, idA)
	if err != nil {
		t.Fatalf("RepositoryStats failed: %v", err)
	}
	if stats.TotalCommands != 4 || stats.SuccessCount != 3 || stats.FailureCount != 1 || stats.UniqueCommands != 2 || stats.SessionCount != 1 {
		t.Fatalf("unexpected RepoStats: %+v", stats)
	}

	summaries, err := store.ListRepositorySummaries(ctx)
	if err != nil || len(summaries) != 2 {
		t.Fatalf("expected 2 summaries, got %+v (err=%v)", summaries, err)
	}

	// Clearing repoA must delete 4 rows in repoA and leave repoB completely untouched.
	deleted, err := store.ClearRepositoryCommands(ctx, idA)
	if err != nil || deleted != 4 {
		t.Fatalf("expected 4 deleted in repoA, got %d (err=%v)", deleted, err)
	}
	cntA, err := store.CountCommands(ctx, idA)
	if err != nil || cntA != 0 {
		t.Fatalf("expected 0 remaining commands in repoA, got %d (err=%v)", cntA, err)
	}
	cntB, err := store.CountCommands(ctx, idB)
	if err != nil || cntB != 1 {
		t.Fatalf("expected repoB untouched (1 command), got %d (err=%v)", cntB, err)
	}

	// FTS5 index must also be clean after deletion.
	matches, err := store.SearchCommands(ctx, idA, SearchOptions{Query: "test"})
	if err != nil || len(matches) != 0 {
		t.Fatalf("expected 0 search matches after clear, got %+v (err=%v)", matches, err)
	}
}

func TestSearchRankedAndNaturalLanguage(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()

	repoA := initTestRepo(t, filepath.Join(base, "repo-a"), "")
	repoB := initTestRepo(t, filepath.Join(base, "repo-b"), "")
	now := time.Now().UTC()

	ingest := func(dir, cmd string, ec int, ts time.Time) *IngestResult {
		t.Helper()
		res, err := Ingest(ctx, store, IngestInput{
			Command:   cmd,
			Cwd:       dir,
			ExitCode:  ec,
			Timestamp: ts,
		})
		if err != nil {
			t.Fatalf("Ingest(%q) failed: %v", cmd, err)
		}
		return res
	}

	// Old, single failed test command vs frequent recent successful test command.
	rA := ingest(repoA, "go test ./old-broken", 1, now.AddDate(0, 0, -30)).Repository
	ingest(repoA, "go test ./...", 0, now.Add(-10*time.Minute))
	ingest(repoA, "go test ./...", 0, now.Add(-5*time.Minute))
	ingest(repoA, "go test ./...", 0, now.Add(-1*time.Minute))
	ingest(repoA, "alembic upgrade head", 0, now.Add(-2*time.Minute))
	// RepoB command must never appear in RepoA results.
	ingest(repoB, "pytest tests/", 0, now)

	ranked, err := store.SearchCommands(ctx, rA.ID, SearchOptions{Query: "go test", Rank: true, Limit: 5})
	if err != nil {
		t.Fatalf("SearchCommands(Rank) failed: %v", err)
	}
	if len(ranked) < 2 || ranked[0].Command != "go test ./..." {
		t.Fatalf("expected frequent recent successful command first, got %+v", ranked)
	}

	nlTests, err := store.SearchCommands(ctx, rA.ID, SearchOptions{Query: "how do i run tests?", NaturalLanguage: true, Limit: 5})
	if err != nil {
		t.Fatalf("SearchCommands(NL tests) failed: %v", err)
	}
	if len(nlTests) == 0 || nlTests[0].Command != "go test ./..." {
		t.Fatalf("expected NL test query to rank go test ./... first, got %+v", nlTests)
	}
	for _, c := range nlTests {
		if strings.Contains(c.Command, "pytest") {
			t.Fatalf("cross-repo leakage in NL search: %q", c.Command)
		}
	}

	nlMigrate, err := store.SearchCommands(ctx, rA.ID, SearchOptions{Query: "run database migrations", NaturalLanguage: true, Limit: 5})
	if err != nil {
		t.Fatalf("SearchCommands(NL migrate) failed: %v", err)
	}
	if len(nlMigrate) == 0 || nlMigrate[0].Command != "alembic upgrade head" {
		t.Fatalf("expected NL migration query to match alembic upgrade head, got %+v", nlMigrate)
	}

	branches, err := store.ListBranchSummaries(ctx, rA.ID)
	if err != nil || len(branches) != 1 || branches[0].Branch != "main" || branches[0].CommandCount != 5 {
		t.Fatalf("unexpected ListBranchSummaries: %+v (err=%v)", branches, err)
	}

	recentTop, err := store.TopCommands(ctx, rA.ID, ListOptions{Limit: 5, Since: now.Add(-1 * time.Hour)})
	if err != nil || len(recentTop) == 0 || recentTop[0].Command != "go test ./..." {
		t.Fatalf("unexpected TopCommands(Since): %+v (err=%v)", recentTop, err)
	}
}
