package watcher

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"autogit/internal/git"
)

// Options configures the recursive debounced filesystem watcher.
type Options struct {
	RootDir        string
	WatchPaths     []string
	IgnorePatterns []string
	Debounce       time.Duration
	MaxWait        time.Duration
	OnError        func(error)
}

// Watcher monitors project directories recursively and emits debounced batches of changed relative paths.
type Watcher struct {
	fsw            *fsnotify.Watcher
	rootDir        string
	ignorePatterns []string
	debounce       time.Duration
	maxWait        time.Duration
	onError        func(error)

	events  chan []string
	paused  atomic.Bool
	mu      sync.Mutex
	watched map[string]struct{}

	stopOnce sync.Once
	done     chan struct{}
}

// New creates and initializes a recursive Watcher over opts.WatchPaths inside opts.RootDir.
func New(opts Options) (*Watcher, error) {
	if opts.RootDir == "" {
		return nil, fmt.Errorf("root directory must not be empty")
	}
	absRoot, err := filepath.Abs(opts.RootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve root directory %q: %w", opts.RootDir, err)
	}
	absRoot = filepath.Clean(absRoot)

	if opts.Debounce <= 0 {
		opts.Debounce = 5 * time.Second
	}

	watchPaths := opts.WatchPaths
	if len(watchPaths) == 0 {
		watchPaths = []string{"."}
	}

	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create fsnotify watcher: %w", err)
	}

	w := &Watcher{
		fsw:            fsw,
		rootDir:        absRoot,
		ignorePatterns: opts.IgnorePatterns,
		debounce:       opts.Debounce,
		maxWait:        opts.MaxWait,
		onError:        opts.OnError,
		events:         make(chan []string, 8),
		watched:        make(map[string]struct{}),
		done:           make(chan struct{}),
	}

	for _, wp := range watchPaths {
		target := filepath.Clean(filepath.Join(absRoot, wp))
		if err := w.addRecursive(target); err != nil {
			_ = fsw.Close()
			return nil, fmt.Errorf("watch path %q: %w", wp, err)
		}
	}

	return w, nil
}

// Events returns the channel receiving debounced, sorted, slash-normalized relative file paths.
func (w *Watcher) Events() <-chan []string {
	return w.events
}

// Pause suppresses filesystem event collection (e.g., while AutoGit runs Git commands).
func (w *Watcher) Pause() {
	w.paused.Store(true)
}

// Resume re-enables filesystem event collection after a Pause.
func (w *Watcher) Resume() {
	w.paused.Store(false)
}

// Start runs the event loop until ctx is canceled or Close is called.
func (w *Watcher) Start(ctx context.Context) {
	defer close(w.done)
	defer close(w.events)

	var (
		timer    *time.Timer
		timerCh  <-chan time.Time
		maxTimer *time.Timer
		maxCh    <-chan time.Time
		pending  = make(map[string]struct{})
	)

	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timerCh = nil
		}
		if maxTimer != nil {
			if !maxTimer.Stop() {
				select {
				case <-maxTimer.C:
				default:
				}
			}
			maxCh = nil
		}
	}
	defer stopTimer()

	resetTimer := func() {
		if timer == nil {
			timer = time.NewTimer(w.debounce)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(w.debounce)
		}
		timerCh = timer.C

		if w.maxWait > 0 && maxCh == nil {
			if maxTimer == nil {
				maxTimer = time.NewTimer(w.maxWait)
			} else {
				if !maxTimer.Stop() {
					select {
					case <-maxTimer.C:
					default:
					}
				}
				maxTimer.Reset(w.maxWait)
			}
			maxCh = maxTimer.C
		}
	}

	flush := func() {
		if len(pending) == 0 {
			return
		}
		stopTimer()
		batch := make([]string, 0, len(pending))
		for p := range pending {
			batch = append(batch, p)
		}
		sort.Strings(batch)
		clear(pending)

		select {
		case w.events <- batch:
		case <-ctx.Done():
		}
	}

	for {
		select {
		case <-ctx.Done():
			return

		case err, ok := <-w.fsw.Errors:
			if !ok {
				return
			}
			if w.onError != nil && err != nil {
				w.onError(err)
			}

		case ev, ok := <-w.fsw.Events:
			if !ok {
				return
			}
			if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
				continue
			}

			rel, ok := w.relPath(ev.Name)
			if !ok {
				continue
			}
			if git.IsIgnored(rel, w.ignorePatterns) {
				continue
			}

			// Watch newly created subdirectories recursively even if we are paused,
			// and record files that might already exist inside them.
			if ev.Op&fsnotify.Create != 0 {
				if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
					addedFiles := w.addDirAndListFiles(ev.Name)
					if !w.paused.Load() {
						for _, f := range addedFiles {
							pending[f] = struct{}{}
						}
						if len(addedFiles) > 0 {
							resetTimer()
						}
					}
					continue
				}
			}

			if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
				w.forgetDir(ev.Name)
			}

			if w.paused.Load() {
				continue
			}

			pending[rel] = struct{}{}
			resetTimer()

		case <-timerCh:
			flush()

		case <-maxCh:
			flush()
		}
	}
}

// Close stops the underlying fsnotify watcher and waits for Start to exit if running.
func (w *Watcher) Close() error {
	var err error
	w.stopOnce.Do(func() {
		err = w.fsw.Close()
	})
	return err
}

func (w *Watcher) addRecursive(target string) error {
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		rel, ok := w.relPath(target)
		if !ok || git.IsIgnored(rel, w.ignorePatterns) {
			return nil
		}
		return w.addSingle(filepath.Dir(target))
	}

	return filepath.WalkDir(target, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if w.onError != nil {
				w.onError(walkErr)
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if rel, ok := w.relPath(p); ok && rel != "." && git.IsIgnored(rel, w.ignorePatterns) {
			return filepath.SkipDir
		}
		if err := w.addSingle(p); err != nil {
			// On Windows or large trees, continue gracefully if a subdirectory vanishes or fails.
			if w.onError != nil {
				w.onError(fmt.Errorf("watch dir %q: %w", p, err))
			}
		}
		return nil
	})
}

func (w *Watcher) addDirAndListFiles(dir string) []string {
	var files []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, ok := w.relPath(p)
		if !ok {
			return nil
		}
		if git.IsIgnored(rel, w.ignorePatterns) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if err := w.addSingle(p); err != nil && w.onError != nil {
				w.onError(fmt.Errorf("watch new dir %q: %w", p, err))
			}
			return nil
		}
		files = append(files, rel)
		return nil
	})
	return files
}

func (w *Watcher) addSingle(dir string) error {
	dir = filepath.Clean(dir)
	w.mu.Lock()
	if _, exists := w.watched[dir]; exists {
		w.mu.Unlock()
		return nil
	}
	w.watched[dir] = struct{}{}
	w.mu.Unlock()

	if err := w.fsw.Add(dir); err != nil {
		w.mu.Lock()
		delete(w.watched, dir)
		w.mu.Unlock()
		return err
	}
	return nil
}

func (w *Watcher) forgetDir(dir string) {
	dir = filepath.Clean(dir)
	w.mu.Lock()
	delete(w.watched, dir)
	w.mu.Unlock()
}

func (w *Watcher) relPath(absPath string) (string, bool) {
	rel, err := filepath.Rel(w.rootDir, filepath.Clean(absPath))
	if err != nil {
		return "", false
	}
	slash := filepath.ToSlash(rel)
	if slash == ".." || len(slash) >= 3 && slash[:3] == "../" {
		return "", false
	}
	return slash, true
}
