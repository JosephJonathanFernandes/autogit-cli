package registry

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRegistryAddRemovePersistAndInspect(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)

	storePath, err := DefaultStorePath()
	if err != nil {
		t.Fatalf("DefaultStorePath failed: %v", err)
	}

	reg, err := Load(storePath)
	if err != nil {
		t.Fatalf("Load empty failed: %v", err)
	}

	repoDir := t.TempDir()
	cmd := exec.Command("git", "init", "-b", "main")
	cmd.Dir = repoDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v %s", err, string(out))
	}

	added, err := reg.Add(repoDir)
	if err != nil || !added {
		t.Fatalf("expected Add to return true, got %v %v", added, err)
	}
	addedAgain, err := reg.Add(repoDir)
	if err != nil || addedAgain {
		t.Fatalf("expected duplicate Add to return false, got %v %v", addedAgain, err)
	}
	if err := reg.Save(storePath); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	reloaded, err := Load(storePath)
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if len(reloaded.List()) != 1 {
		t.Fatalf("expected 1 repo, got %v", reloaded.List())
	}

	invalidDir := filepath.Join(t.TempDir(), "not-a-repo")
	_ = os.MkdirAll(invalidDir, 0o755)
	statuses := InspectAll(context.Background(), []string{repoDir, invalidDir})
	if len(statuses) != 2 {
		t.Fatalf("expected 2 statuses, got %d", len(statuses))
	}
	if !statuses[0].Valid || statuses[0].Branch != "main" {
		t.Fatalf("expected valid main repo status, got %+v", statuses[0])
	}
	if statuses[1].Valid || statuses[1].Error == "" {
		t.Fatalf("expected invalid repo status with error, got %+v", statuses[1])
	}

	removed, err := reloaded.Remove(repoDir)
	if err != nil || !removed {
		t.Fatalf("expected Remove true, got %v %v", removed, err)
	}
	if len(reloaded.List()) != 0 {
		t.Fatalf("expected empty registry after Remove, got %v", reloaded.List())
	}
}
