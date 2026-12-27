package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"autogit/internal/config"
	"autogit/internal/git"
	"autogit/internal/logger"
	"autogit/internal/message"
	"autogit/internal/notify"
	"autogit/internal/watcher"
)

// ErrCycleInProgress is returned when RunOnce is called while another cycle is already executing.
var ErrCycleInProgress = errors.New("an AutoGit cycle is already in progress")

// ErrRunnerPaused is returned when AutoGit is temporarily paused via `autogit pause`.
var ErrRunnerPaused = errors.New("AutoGit is currently paused")

// Runner orchestrates safe staging, commit message generation, committing, pushing, notifications, and watching.
type Runner struct {
	Repo      *git.Repository
	GitDir    string
	Config    config.Config
	Generator message.Generator
	Notifier  notify.Notifier
	Logger    *logger.Logger
	Input     io.Reader
	Output    io.Writer

	running    atomic.Bool
	lastCommit time.Time

	// Override for tests to shorten retry backoff, debounce, max wait, stop-file polling, or file size limit.
	PushBaseDelay     time.Duration
	PushMaxDelay      time.Duration
	StopPollEvery     time.Duration
	DebounceDur       time.Duration
	MaxWaitDur        time.Duration
	MinCommitInterval time.Duration
	MaxFileSizeBytes  int64
}

// RunOptions customizes a single cycle execution.
type RunOptions struct {
	DryRun bool
}

// CycleResult summarizes the outcome of one add/commit/push execution cycle.
type CycleResult struct {
	DryRun           bool
	StagedFiles      []string
	SkippedSensitive []string
	SkippedIgnored   []string
	SkippedLarge     []string
	CommitMessage    string
	CommitHash       string
	Pushed           bool
	Declined         bool
	PausedReason     string
	PushError        error
}

// New creates a Runner using the repository, configuration, and logger.
// It automatically merges patterns from `.autogitignore` (if present), configures
// notifications, and wires the deterministic or opt-in AI message generator.
func New(repo *git.Repository, gitDir string, cfg config.Config, lg *logger.Logger) *Runner {
	if lg == nil {
		lg = logger.NewConsoleOnly(os.Stdout)
	}

	if extraIgnore, err := git.LoadAutoGitIgnore(repo.Root); err != nil {
		lg.Warn("failed to load %s: %v", git.AutoGitIgnoreFile, err)
	} else if len(extraIgnore) > 0 {
		cfg.Ignore = git.MergeIgnorePatterns(cfg.Ignore, extraIgnore)
	}

	gen := message.NewGeneratorFromConfig(cfg, func(err error) {
		lg.Warn("AI commit message generator failed; falling back to deterministic generator: %v", err)
	})
	notifier := notify.NewFromConfig(cfg.Notifications, func(err error) {
		lg.Warn("notification delivery failed: %v", err)
	})

	return &Runner{
		Repo:              repo,
		GitDir:            gitDir,
		Config:            cfg,
		Generator:         gen,
		Notifier:          notifier,
		Logger:            lg,
		Input:             os.Stdin,
		Output:            os.Stdout,
		PushBaseDelay:     2 * time.Second,
		PushMaxDelay:      30 * time.Second,
		StopPollEvery:     250 * time.Millisecond,
		DebounceDur:       time.Duration(cfg.DebounceSeconds) * time.Second,
		MaxWaitDur:        time.Duration(cfg.MaxWaitSeconds) * time.Second,
		MinCommitInterval: time.Duration(cfg.MinCommitIntervalSeconds) * time.Second,
		MaxFileSizeBytes:  int64(cfg.MaxFileSizeMB) * 1024 * 1024,
	}
}

// RunOnce executes a single safe add/commit/push cycle.
// It uses a non-blocking atomic guard to prevent concurrent or duplicate executions.
func (r *Runner) RunOnce(ctx context.Context) (*CycleResult, error) {
	return r.RunOnceWithOptions(ctx, RunOptions{})
}

// RunOnceWithOptions executes a single cycle with optional dry-run preview mode.
func (r *Runner) RunOnceWithOptions(ctx context.Context, opts RunOptions) (*CycleResult, error) {
	if !r.running.CompareAndSwap(false, true) {
		return nil, ErrCycleInProgress
	}
	defer r.running.Store(false)

	res := &CycleResult{DryRun: opts.DryRun}

	if !opts.DryRun {
		if ps, paused := ReadPauseState(r.GitDir); paused {
			reason := "AutoGit is paused"
			if ps.Reason != "" {
				reason += ": " + ps.Reason
			}
			if ps.Until != nil {
				reason += fmt.Sprintf(" (until %s)", ps.Until.Format("15:04:05"))
			}
			res.PausedReason = reason
			r.Logger.Info("%s; skipping cycle", reason)
			return res, ErrRunnerPaused
		}
	}

	status, err := r.Repo.Status(ctx)
	if err != nil {
		r.Logger.Error("status check failed: %v", err)
		return res, err
	}
	if status.HasStaged() {
		res.PausedReason = git.ErrUserStagedChanges.Error()
		r.Logger.Warn("%s", res.PausedReason)
		r.emitNotification(ctx, notify.EventPaused, "AutoGit Paused", res.PausedReason)
		return res, git.ErrUserStagedChanges
	}
	if status.HasConflicts() {
		res.PausedReason = git.ErrMergeConflicts.Error()
		r.Logger.Warn("%s", res.PausedReason)
		r.emitNotification(ctx, notify.EventPaused, "AutoGit Paused", res.PausedReason)
		return res, git.ErrMergeConflicts
	}
	if !status.HasUnstagedOrUntracked() {
		r.Logger.Info("working tree is clean; nothing to do")
		return res, nil
	}

	if len(r.Config.ProtectedBranches) > 0 {
		if branch, bErr := r.resolveBranch(ctx); bErr == nil && git.IsProtectedBranch(branch, r.Config.ProtectedBranches) {
			res.PausedReason = fmt.Sprintf("branch %q is protected; pausing automatic commit", branch)
			r.Logger.Warn("%s", res.PausedReason)
			r.emitNotification(ctx, notify.EventPaused, "AutoGit Paused", res.PausedReason)
			return res, git.ErrProtectedBranch
		}
	}

	stageOpts := git.StageOptions{
		WatchPaths:        r.Config.Watch,
		IgnorePatterns:    r.effectiveIgnorePatterns(),
		SensitivePatterns: r.Config.SensitivePatterns,
		MaxFileSizeBytes:  r.MaxFileSizeBytes,
	}

	if opts.DryRun {
		preview, candidates, err := r.Repo.PreviewEligible(ctx, stageOpts)
		if err != nil {
			if errors.Is(err, git.ErrUserStagedChanges) || errors.Is(err, git.ErrMergeConflicts) {
				res.PausedReason = err.Error()
				r.Logger.Warn("%s", err.Error())
			}
			return res, err
		}
		res.StagedFiles = candidates
		res.SkippedSensitive = preview.SkippedSensitive
		res.SkippedIgnored = preview.SkippedIgnored
		res.SkippedLarge = preview.SkippedLarge
		if len(candidates) == 0 {
			return res, nil
		}
		summary := r.Repo.PreviewDiffSummary(ctx, candidates, preview.Changes, r.Config.CommitPrefix)
		msg, err := r.Generator.Generate(ctx, summary)
		if err != nil {
			return res, err
		}
		res.CommitMessage = msg
		return res, nil
	}

	stageRes, err := r.Repo.StageEligible(ctx, stageOpts)
	if err != nil {
		if errors.Is(err, git.ErrUserStagedChanges) || errors.Is(err, git.ErrMergeConflicts) {
			res.PausedReason = err.Error()
			r.Logger.Warn("%s", err.Error())
			r.emitNotification(ctx, notify.EventPaused, "AutoGit Paused", err.Error())
		} else {
			r.Logger.Error("staging failed: %v", err)
		}
		return res, err
	}

	res.StagedFiles = stageRes.Staged
	res.SkippedSensitive = stageRes.SkippedSensitive
	res.SkippedIgnored = stageRes.SkippedIgnored
	res.SkippedLarge = stageRes.SkippedLarge

	for _, sf := range stageRes.SkippedSensitive {
		r.Logger.Warn("skipped sensitive file (never auto-staged): %s", sf)
	}
	for _, lf := range stageRes.SkippedLarge {
		r.Logger.Warn("skipped oversized file (> %d MB): %s", r.Config.MaxFileSizeMB, lf)
	}
	if len(stageRes.Staged) == 0 {
		r.Logger.Info("no eligible files to stage")
		return res, nil
	}
	r.Logger.Info("staged %d file(s): %s", len(stageRes.Staged), strings.Join(stageRes.Staged, ", "))

	if !r.Config.AutoCommit {
		r.Logger.Info("auto_commit is disabled; staged changes left in index")
		return res, nil
	}

	if r.Config.Checks.Enabled && len(r.Config.Checks.Commands) > 0 {
		r.Logger.Info("running %d pre-commit safety check(s)...", len(r.Config.Checks.Commands))
		if err := RunPreCommitChecks(ctx, r.Repo.Root, r.Config.Checks); err != nil {
			if unstageErr := r.Repo.UnstageFiles(ctx, stageRes.Staged); unstageErr != nil {
				r.Logger.Error("failed to unstage files after failed check: %v", unstageErr)
			}
			r.Logger.Error("%v (unstaged %d file(s); working tree untouched)", err, len(stageRes.Staged))
			r.emitNotification(ctx, notify.EventError, "AutoGit Pre-Commit Check Failed", err.Error())
			return res, err
		}
		r.Logger.Info("all pre-commit safety checks passed")
	}

	summary, err := r.Repo.StagedDiffSummary(ctx, r.Config.CommitPrefix)
	if err != nil {
		r.Logger.Error("failed to inspect staged diff: %v", err)
		return res, err
	}
	if len(summary.Files) == 0 {
		r.Logger.Info("staged diff is empty; skipping commit")
		return res, nil
	}

	msg, err := r.Generator.Generate(ctx, summary)
	if err != nil {
		r.Logger.Error("failed to generate commit message: %v", err)
		return res, err
	}
	res.CommitMessage = msg

	if r.Config.RequireConfirmation {
		approved, confirmErr := r.promptConfirmation(msg, stageRes.Staged)
		if confirmErr != nil {
			_ = r.Repo.UnstageFiles(ctx, stageRes.Staged)
			r.Logger.Error("confirmation failed (unstaged AutoGit changes): %v", confirmErr)
			return res, confirmErr
		}
		if !approved {
			if unstageErr := r.Repo.UnstageFiles(ctx, stageRes.Staged); unstageErr != nil {
				r.Logger.Error("failed to unstage declined files: %v", unstageErr)
			}
			res.Declined = true
			r.Logger.Info("commit declined by user; unstaged %d file(s)", len(stageRes.Staged))
			return res, nil
		}
	}

	hash, err := r.Repo.Commit(ctx, msg)
	if err != nil {
		if errors.Is(err, git.ErrNothingToCommit) {
			r.Logger.Info("nothing to commit (empty commit prevented)")
			return res, nil
		}
		r.Logger.Error("commit failed: %v", err)
		r.emitNotification(ctx, notify.EventError, "AutoGit Commit Failed", err.Error())
		return res, err
	}
	res.CommitHash = hash
	r.lastCommit = time.Now()
	r.Logger.Info("committed %s: %s", hash, msg)
	r.emitNotification(ctx, notify.EventCommit, "AutoGit Committed "+hash, msg)

	if !r.Config.AutoPush {
		r.Logger.Info("auto_push is disabled; local commit %s retained", hash)
		return res, nil
	}

	branch, err := r.resolveBranch(ctx)
	if err != nil {
		res.PushError = err
		r.Logger.Error("cannot push commit %s: %v (local commit preserved)", hash, err)
		r.emitNotification(ctx, notify.EventPushFailed, "AutoGit Push Failed", err.Error())
		return res, err
	}

	hasRemote, err := r.Repo.HasRemote(ctx, r.Config.Remote)
	if err != nil {
		res.PushError = err
		r.Logger.Error("failed to verify remote %q: %v (local commit %s preserved)", r.Config.Remote, err, hash)
		r.emitNotification(ctx, notify.EventPushFailed, "AutoGit Push Failed", err.Error())
		return res, err
	}
	if !hasRemote {
		pushErr := &git.PushError{
			Kind:      git.PushErrNoRemote,
			Retryable: false,
			Message:   fmt.Sprintf("remote %q is not configured", r.Config.Remote),
			Hint:      "local commit is preserved; configure the remote or update 'remote' in .autogit.json",
		}
		res.PushError = pushErr
		r.Logger.Error("%s (commit %s)", pushErr.Error(), hash)
		r.emitNotification(ctx, notify.EventPushFailed, "AutoGit Push Failed", pushErr.Error())
		return res, pushErr
	}

	if r.Config.PullBeforePush == "ff-only" {
		if err := r.Repo.PullFFOnly(ctx, r.Config.Remote, branch); err != nil {
			res.PushError = err
			r.Logger.Warn("pull --ff-only before push failed (local commit %s preserved): %v", hash, err)
			r.emitNotification(ctx, notify.EventPushFailed, "AutoGit Sync Failed", err.Error())
			return res, err
		}
		r.Logger.Info("fast-forward synced with %s/%s", r.Config.Remote, branch)
	}

	pushOpts := git.PushOptions{
		MaxRetries: r.Config.RetryAttempts,
		BaseDelay:  r.PushBaseDelay,
		MaxDelay:   r.PushMaxDelay,
		OnRetry: func(attempt int, delay time.Duration, pErr *git.PushError) {
			r.Logger.Warn("push attempt %d failed (%s); retrying in %s", attempt, pErr.Kind, delay)
		},
	}

	if err := r.Repo.PushWithRetry(ctx, r.Config.Remote, branch, pushOpts); err != nil {
		res.PushError = err
		r.Logger.Error("push to %s/%s failed (local commit %s preserved): %v", r.Config.Remote, branch, hash, err)
		r.emitNotification(ctx, notify.EventPushFailed, "AutoGit Push Failed", err.Error())
		return res, err
	}

	res.Pushed = true
	r.Logger.Info("pushed %s to %s/%s", hash, r.Config.Remote, branch)
	return res, nil
}

// Start acquires the PID lock, watches project files recursively, and runs safe
// add/commit/push cycles on debounced changes until signaled or stopped via sentinel file.
func (r *Runner) Start(ctx context.Context) error {
	if err := AcquirePIDLock(r.GitDir); err != nil {
		return err
	}
	defer ReleasePIDLock(r.GitDir)

	runCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	debounce := r.DebounceDur
	if debounce <= 0 {
		debounce = time.Duration(r.Config.DebounceSeconds) * time.Second
	}
	maxWait := r.MaxWaitDur
	if maxWait <= 0 && r.Config.MaxWaitSeconds > 0 {
		maxWait = time.Duration(r.Config.MaxWaitSeconds) * time.Second
	}
	minInterval := r.MinCommitInterval
	if minInterval <= 0 && r.Config.MinCommitIntervalSeconds > 0 {
		minInterval = time.Duration(r.Config.MinCommitIntervalSeconds) * time.Second
	}

	w, err := watcher.New(watcher.Options{
		RootDir:        r.Repo.WorkDir,
		WatchPaths:     r.Config.Watch,
		IgnorePatterns: r.effectiveIgnorePatterns(),
		Debounce:       debounce,
		MaxWait:        maxWait,
		OnError: func(err error) {
			r.Logger.Warn("watcher error: %v", err)
		},
	})
	if err != nil {
		return fmt.Errorf("start watcher: %w", err)
	}
	defer w.Close()

	go w.Start(runCtx)

	branch, _ := r.resolveBranch(runCtx)
	if branch == "" {
		branch = "(unknown)"
	}
	r.Logger.Info("AutoGit started (pid=%d, root=%s, branch=%s, remote=%s, debounce=%s, max_wait=%s, min_interval=%s)",
		os.Getpid(), r.Repo.Root, branch, r.Config.Remote, debounce, maxWait, minInterval)

	pollEvery := r.StopPollEvery
	if pollEvery <= 0 {
		pollEvery = 250 * time.Millisecond
	}
	stopTicker := time.NewTicker(pollEvery)
	defer stopTicker.Stop()

	for {
		select {
		case <-runCtx.Done():
			r.Logger.Info("AutoGit shutting down gracefully")
			return nil

		case <-stopTicker.C:
			if StopRequested(r.GitDir) {
				r.Logger.Info("stop signal received; AutoGit shutting down gracefully")
				return nil
			}

		case batch, ok := <-w.Events():
			if !ok {
				r.Logger.Info("watcher stopped; AutoGit exiting")
				return nil
			}
			r.Logger.Info("detected %d changed path(s): %s", len(batch), strings.Join(batch, ", "))

			if !r.waitMinCommitInterval(runCtx, minInterval, pollEvery) {
				r.Logger.Info("AutoGit shutting down gracefully during cooldown")
				return nil
			}

			// Pause watcher during Git operations to prevent self-triggered feedback loops.
			w.Pause()
			_, err := r.RunOnce(runCtx)
			// Brief settle period before resuming so OS-buffered metadata events don't re-trigger.
			time.Sleep(150 * time.Millisecond)
			w.Resume()

			if err != nil && !errors.Is(err, ErrCycleInProgress) {
				if errors.Is(err, git.ErrUserStagedChanges) || errors.Is(err, git.ErrMergeConflicts) {
					r.Logger.Warn("automatic commit paused until index/conflicts are resolved")
				}
			}
		}
	}
}

func (r *Runner) waitMinCommitInterval(ctx context.Context, minInterval, pollEvery time.Duration) bool {
	if minInterval <= 0 || r.lastCommit.IsZero() {
		return true
	}
	remaining := minInterval - time.Since(r.lastCommit)
	if remaining <= 0 {
		return true
	}
	r.Logger.Info("waiting %s to respect min_commit_interval_seconds", remaining.Round(time.Millisecond))
	deadline := time.Now().Add(remaining)
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			if StopRequested(r.GitDir) {
				return false
			}
		}
	}
	return true
}

func (r *Runner) effectiveIgnorePatterns() []string {
	extra, err := git.LoadAutoGitIgnore(r.Repo.Root)
	if err != nil || len(extra) == 0 {
		return r.Config.Ignore
	}
	return git.MergeIgnorePatterns(r.Config.Ignore, extra)
}

func (r *Runner) emitNotification(ctx context.Context, kind notify.EventKind, title, msg string) {
	if r.Notifier == nil {
		return
	}
	_ = r.Notifier.Notify(ctx, notify.Event{
		Kind:      kind,
		Title:     title,
		Message:   msg,
		RepoRoot:  r.Repo.Root,
		Timestamp: time.Now(),
	})
}

func (r *Runner) resolveBranch(ctx context.Context) (string, error) {
	if strings.TrimSpace(r.Config.Branch) != "" {
		return strings.TrimSpace(r.Config.Branch), nil
	}
	return r.Repo.CurrentBranch(ctx)
}

func (r *Runner) promptConfirmation(msg string, staged []string) (bool, error) {
	out := r.Output
	if out == nil {
		out = os.Stdout
	}
	in := r.Input
	if in == nil {
		in = os.Stdin
	}

	fmt.Fprintf(out, "\nAutoGit is ready to commit %d file(s):\n", len(staged))
	for _, f := range staged {
		fmt.Fprintf(out, "  - %s\n", f)
	}
	fmt.Fprintf(out, "Commit message: %s\n", msg)
	fmt.Fprintf(out, "Proceed with commit? [y/N]: ")

	reader := bufio.NewReader(in)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read confirmation input: %w", err)
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}
