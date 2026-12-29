package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRepositoryInsightsAndCompact(t *testing.T) {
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
		dur int64
	}{
		{repoA, "go test ./...", 0, 1200},
		{repoA, "go test ./...", 1, 1400},
		{repoA, "go build ./cmd/autogit", 0, 400},
		{repoA, "broken-cmd", 2, 50},
		{repoA, "broken-cmd", 2, 60},
		{repoB, "pytest", 1, 9000},
	} {
		res, err := Ingest(ctx, store, IngestInput{
			Command:    spec.cmd,
			Cwd:        spec.dir,
			ExitCode:   spec.ec,
			DurationMS: spec.dur,
			Timestamp:  now.Add(time.Duration(i) * 5 * time.Second),
		})
		if err != nil {
			t.Fatal(err)
		}
		if spec.dir == repoA {
			idA = res.Repository.ID
		}
	}

	ins, err := store.RepositoryInsights(ctx, idA, 5)
	if err != nil {
		t.Fatalf("RepositoryInsights failed: %v", err)
	}
	if len(ins.SlowestCommands) == 0 || ins.SlowestCommands[0].Command != "go test ./..." || ins.SlowestCommands[0].AvgDurationMS != 1300 {
		t.Fatalf("unexpected slowest commands: %+v", ins.SlowestCommands)
	}
	if len(ins.FailingCommands) == 0 || ins.FailingCommands[0].Command != "broken-cmd" || ins.FailingCommands[0].Failures != 2 {
		t.Fatalf("unexpected failing commands: %+v", ins.FailingCommands)
	}
	for _, s := range ins.SlowestCommands {
		if s.Command == "pytest" {
			t.Fatal("cross-repo leakage in SlowestCommands")
		}
	}

	comp, err := store.Compact(ctx)
	if err != nil || comp.AfterBytes <= 0 {
		t.Fatalf("Compact failed: %+v err=%v", comp, err)
	}
	if cnt, err := store.CountCommands(ctx, idA); err != nil || cnt != 5 {
		t.Fatalf("expected 5 commands preserved after Compact, got %d (err=%v)", cnt, err)
	}
}
