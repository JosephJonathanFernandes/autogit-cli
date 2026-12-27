package watcher

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestWatcherDetectsChangesAndDebouncesBurst(t *testing.T) {
	root := t.TempDir()
	w, err := New(Options{
		RootDir:        root,
		WatchPaths:     []string{"."},
		IgnorePatterns: []string{".git", "node_modules", "dist"},
		Debounce:       120 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Start(ctx)

	target := filepath.Join(root, "main.go")
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(target, []byte("package main\n// edit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	select {
	case batch := <-w.Events():
		if !slices.Contains(batch, "main.go") {
			t.Fatalf("expected main.go in batch, got %v", batch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for debounced event batch")
	}

	// Ensure no duplicate extra batch arrives immediately from the same burst.
	select {
	case extra := <-w.Events():
		t.Fatalf("expected burst to coalesce into a single batch, got extra: %v", extra)
	case <-time.After(250 * time.Millisecond):
	}
}

func TestWatcherIgnoresConfiguredAndTempFiles(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{".git", "node_modules", "dist"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	w, err := New(Options{
		RootDir:        root,
		WatchPaths:     []string{"."},
		IgnorePatterns: []string{".git", "node_modules", "dist"},
		Debounce:       100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Start(ctx)

	// Write ignored and temp files.
	_ = os.WriteFile(filepath.Join(root, ".git", "index"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "node_modules", "pkg.js"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "dist", "bundle.js"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "draft.tmp"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "editor.swp"), []byte("x"), 0o644)

	select {
	case batch := <-w.Events():
		t.Fatalf("expected ignored/temp files to produce no batch, got %v", batch)
	case <-time.After(350 * time.Millisecond):
	}
}

func TestWatcherDetectsNewSubdirectoryAndRenameDelete(t *testing.T) {
	root := t.TempDir()
	w, err := New(Options{
		RootDir:        root,
		WatchPaths:     []string{"."},
		IgnorePatterns: []string{".git"},
		Debounce:       100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Start(ctx)

	sub := filepath.Join(root, "pkg", "auth")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	oldFile := filepath.Join(sub, "old.go")
	if err := os.WriteFile(oldFile, []byte("package auth\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case batch := <-w.Events():
		if !slices.Contains(batch, "pkg/auth/old.go") {
			t.Fatalf("expected pkg/auth/old.go, got %v", batch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for new subdirectory file event")
	}

	newFile := filepath.Join(sub, "new.go")
	if err := os.Rename(oldFile, newFile); err != nil {
		t.Fatal(err)
	}

	select {
	case batch := <-w.Events():
		if !slices.Contains(batch, "pkg/auth/new.go") && !slices.Contains(batch, "pkg/auth/old.go") {
			t.Fatalf("expected rename event paths, got %v", batch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for rename event")
	}

	if err := os.Remove(newFile); err != nil {
		t.Fatal(err)
	}

	select {
	case batch := <-w.Events():
		if !slices.Contains(batch, "pkg/auth/new.go") {
			t.Fatalf("expected delete event for pkg/auth/new.go, got %v", batch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for delete event")
	}
}

func TestWatcherPauseSuppressesEvents(t *testing.T) {
	root := t.TempDir()
	w, err := New(Options{
		RootDir:    root,
		WatchPaths: []string{"."},
		Debounce:   80 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Start(ctx)

	w.Pause()
	_ = os.WriteFile(filepath.Join(root, "paused.txt"), []byte("ignored while paused"), 0o644)
	select {
	case batch := <-w.Events():
		t.Fatalf("expected no events while paused, got %v", batch)
	case <-time.After(250 * time.Millisecond):
	}

	w.Resume()
	_ = os.WriteFile(filepath.Join(root, "resumed.txt"), []byte("detected after resume"), 0o644)
	select {
	case batch := <-w.Events():
		if !slices.Contains(batch, "resumed.txt") {
			t.Fatalf("expected resumed.txt, got %v", batch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for event after Resume")
	}
}

func TestWatcherMaxWaitFlushesContinuousWrites(t *testing.T) {
	root := t.TempDir()
	w, err := New(Options{
		RootDir:    root,
		WatchPaths: []string{"."},
		Debounce:   300 * time.Millisecond,
		MaxWait:    200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer w.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Start(ctx)

	target := filepath.Join(root, "stream.go")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 12; i++ {
			_ = os.WriteFile(target, []byte("package main\n// tick\n"), 0o644)
			time.Sleep(60 * time.Millisecond)
		}
	}()

	select {
	case batch := <-w.Events():
		if !slices.Contains(batch, "stream.go") {
			t.Fatalf("expected stream.go in max-wait batch, got %v", batch)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for MaxWait flush during continuous writes")
	}
	<-done
}
