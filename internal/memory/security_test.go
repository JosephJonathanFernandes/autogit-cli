package memory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSanitizeCommandRedactionAndExclusion(t *testing.T) {
	opts := PrivacyOptions{RedactSecrets: true}

	cases := []struct {
		name     string
		input    string
		secret   string
		wantSub  string
		wantHide bool
	}{
		{"env assignment", "OPENAI_API_KEY=sk-1234567890abcdef1234 go test", "sk-1234567890abcdef1234", "[REDACTED]", true},
		{"powershell env", `$env:GITHUB_TOKEN = "ghp_1234567890abcdefghijklmnop"`, "ghp_1234567890abcdefghijklmnop", "[REDACTED]", true},
		{"export secret", `export AWS_SECRET_ACCESS_KEY='supersecretvalue'`, "supersecretvalue", "[REDACTED]", true},
		{"cli flag", `docker login --password mysecretpass registry.example.com`, "mysecretpass", "[REDACTED]", true},
		{"auth header", `curl -H "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcDEF123456" https://api.example.com`, "eyJhbGciOiJIUzI1NiJ9", "[REDACTED]", true},
		{"url creds", `git clone https://alice:s3cr3t@github.com/org/repo.git`, "s3cr3t", "https://alice:[REDACTED]@github.com", true},
		{"aws key", `echo AKIAIOSFODNN7EXAMPLE`, "AKIAIOSFODNN7EXAMPLE", "[REDACTED]", true},
		{"private key", `echo "-----BEGIN RSA PRIVATE KEY-----"`, "BEGIN RSA PRIVATE KEY", "[REDACTED_PRIVATE_KEY]", true},
		{"safe command", `go test -v ./internal/git`, "", "go test -v ./internal/git", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := SanitizeCommand(tc.input, opts)
			if res.Excluded {
				t.Fatalf("unexpected exclusion for %q", tc.input)
			}
			if tc.wantHide {
				if !res.Redacted {
					t.Fatalf("expected Redacted=true for %q, got %+v", tc.input, res)
				}
				if strings.Contains(res.Command, tc.secret) {
					t.Fatalf("secret %q leaked in %q", tc.secret, res.Command)
				}
			} else if res.Redacted {
				t.Fatalf("false positive redaction for safe command %q -> %q", tc.input, res.Command)
			}
			if !strings.Contains(res.Command, tc.wantSub) {
				t.Fatalf("expected %q in %q", tc.wantSub, res.Command)
			}
		})
	}

	// ExcludeSensitive drops the entire command instead of redacting.
	dropRes := SanitizeCommand("TOKEN=abc1234567890 curl https://example.com", PrivacyOptions{
		RedactSecrets:    true,
		ExcludeSensitive: true,
	})
	if !dropRes.Excluded || dropRes.Reason != "sensitive_command" {
		t.Fatalf("expected sensitive exclusion, got %+v", dropRes)
	}

	// Custom ExcludePatterns support substring, glob, and regex ("re:").
	patOpts := PrivacyOptions{
		ExcludePatterns: []string{"vault login", "secret*", `re:^ssh\s+-i\s+`},
	}
	for _, cmd := range []string{
		"VAULT LOGIN -method=oidc",
		"echo secret_dump",
		"ssh -i ~/.ssh/id_rsa prod",
	} {
		r := SanitizeCommand(cmd, patOpts)
		if !r.Excluded || r.Reason != "excluded_pattern" {
			t.Fatalf("expected pattern exclusion for %q, got %+v", cmd, r)
		}
	}
}

func TestIngestPrivacySkipsExcludedAndRedacts(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	repoDir := initTestRepo(t, filepath.Join(t.TempDir(), "priv-repo"), "")

	rDrop, err := Ingest(ctx, store, IngestInput{
		Command: "API_KEY=secret123456789 ./run.sh",
		Cwd:     repoDir,
		Privacy: PrivacyOptions{ExcludeSensitive: true},
	})
	if err != nil || !rDrop.Excluded {
		t.Fatalf("expected excluded ingest, got res=%+v err=%v", rDrop, err)
	}

	rRed, err := Ingest(ctx, store, IngestInput{
		Command: "API_KEY=secret123456789 ./run.sh",
		Cwd:     repoDir,
		Privacy: PrivacyOptions{RedactSecrets: true},
	})
	if err != nil || !rRed.Redacted || strings.Contains(rRed.Command.Command, "secret123456789") {
		t.Fatalf("expected redacted ingest, got res=%+v err=%v", rRed, err)
	}

	cnt, err := store.CountCommands(ctx, rRed.Repository.ID)
	if err != nil || cnt != 1 {
		t.Fatalf("expected only 1 stored command, got %d (err=%v)", cnt, err)
	}
}

func TestRetentionPruning(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	base := t.TempDir()
	repoA := initTestRepo(t, filepath.Join(base, "repo-a"), "")
	repoB := initTestRepo(t, filepath.Join(base, "repo-b"), "")

	oldTime := time.Now().UTC().AddDate(0, 0, -45)
	newTime := time.Now().UTC()

	oldA, err := Ingest(ctx, store, IngestInput{Command: "old command alpha", Cwd: repoA, SessionID: "s-old", Timestamp: oldTime})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Ingest(ctx, store, IngestInput{Command: "new command alpha", Cwd: repoA, SessionID: "s-new", Timestamp: newTime}); err != nil {
		t.Fatal(err)
	}
	oldB, err := Ingest(ctx, store, IngestInput{Command: "old command beta", Cwd: repoB, SessionID: "s-old-b", Timestamp: oldTime})
	if err != nil {
		t.Fatal(err)
	}

	deleted, err := store.PruneOlderThan(ctx, 30, oldA.Repository.ID)
	if err != nil || deleted != 1 {
		t.Fatalf("expected 1 pruned command in repoA, got %d (err=%v)", deleted, err)
	}
	if cntA, _ := store.CountCommands(ctx, oldA.Repository.ID); cntA != 1 {
		t.Fatalf("expected 1 remaining command in repoA, got %d", cntA)
	}
	if cntB, _ := store.CountCommands(ctx, oldB.Repository.ID); cntB != 1 {
		t.Fatalf("repo-scoped prune must not delete repoB rows, got %d", cntB)
	}

	// Global prune cleans repoB's expired command too.
	deletedAll, err := store.PruneOlderThan(ctx, 30, 0)
	if err != nil || deletedAll != 1 {
		t.Fatalf("expected 1 globally pruned command, got %d (err=%v)", deletedAll, err)
	}
}

func TestMemoryPauseStateAndAutoExpiry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	pausePath, err := DefaultPauseFilePath()
	if err != nil {
		t.Fatal(err)
	}

	if _, paused := ReadPauseState(pausePath); paused {
		t.Fatal("expected not paused initially")
	}

	if err := WritePauseState(pausePath, 0, "sensitive session"); err != nil {
		t.Fatal(err)
	}
	st, paused := ReadPauseState(pausePath)
	if !paused || st.Reason != "sensitive session" || !st.Until.IsZero() {
		t.Fatalf("unexpected indefinite pause state: %+v paused=%v", st, paused)
	}

	if err := ClearPauseState(pausePath); err != nil {
		t.Fatal(err)
	}
	if _, paused := ReadPauseState(pausePath); paused {
		t.Fatal("expected resumed after ClearPauseState")
	}

	// Expired timed pause auto-clears.
	if err := WritePauseState(pausePath, 40*time.Millisecond, "short"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	if _, paused := ReadPauseState(pausePath); paused {
		t.Fatal("expected timed pause to auto-expire")
	}
}

func TestIntegrityRebuildAndCorruptRecovery(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "memory.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ok, detail, err := store.CheckIntegrity(ctx)
	if err != nil || !ok {
		_ = store.Close()
		t.Fatalf("expected healthy DB, ok=%v detail=%q err=%v", ok, detail, err)
	}
	if err := store.RebuildFTS(ctx); err != nil {
		_ = store.Close()
		t.Fatalf("RebuildFTS failed: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Overwrite with garbage to simulate corruption and verify safe backup + recovery.
	if err := os.WriteFile(dbPath, []byte("not a sqlite database"), 0o644); err != nil {
		t.Fatal(err)
	}
	backup, err := RecoverCorruptDB(dbPath)
	if err != nil {
		t.Fatalf("RecoverCorruptDB failed: %v", err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("expected backup file at %q: %v", backup, err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open after RecoverCorruptDB failed: %v", err)
	}
	defer reopened.Close()
	if ok, detail, err := reopened.CheckIntegrity(ctx); err != nil || !ok {
		t.Fatalf("recovered DB not healthy: ok=%v detail=%q err=%v", ok, detail, err)
	}
}
