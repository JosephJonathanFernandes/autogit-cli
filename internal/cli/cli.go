package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"autogit/internal/config"
	"autogit/internal/git"
	"autogit/internal/logger"
	"autogit/internal/memory"
	"autogit/internal/registry"
	"autogit/internal/runner"
)

// Version is the current AutoGit CLI version.
const Version = "v1.5.0"

// Options configures CLI execution (primarily for testing).
type Options struct {
	WorkDir string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
}

// Execute runs the AutoGit CLI with the provided arguments and returns an exit code.
func Execute(ctx context.Context, args []string, opts Options) int {
	if opts.WorkDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(defaultWriter(opts.Stderr, os.Stderr), "error: determine working directory: %v\n", err)
			return 1
		}
		opts.WorkDir = wd
	}
	stdout := defaultWriter(opts.Stdout, os.Stdout)
	stderr := defaultWriter(opts.Stderr, os.Stderr)
	stdin := opts.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}

	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	cmd := args[0]
	cmdArgs := args[1:]

	var err error
	switch cmd {
	case "init":
		err = cmdInit(ctx, opts.WorkDir, cmdArgs, stdin, stdout)
	case "start":
		err = cmdStart(ctx, opts.WorkDir, cmdArgs, stdin, stdout)
	case "stop":
		err = cmdStop(ctx, opts.WorkDir, stdout)
	case "pause":
		err = cmdPause(ctx, opts.WorkDir, cmdArgs, stdout)
	case "resume":
		err = cmdResume(ctx, opts.WorkDir, stdout)
	case "status":
		err = cmdStatus(ctx, opts.WorkDir, cmdArgs, stdout)
	case "run":
		err = cmdRun(ctx, opts.WorkDir, cmdArgs, stdin, stdout)
	case "undo":
		err = cmdUndo(ctx, opts.WorkDir, stdout)
	case "sync":
		err = cmdSync(ctx, opts.WorkDir, stdout)
	case "history":
		err = cmdHistory(ctx, opts.WorkDir, cmdArgs, stdout)
	case "diff":
		err = cmdDiff(ctx, opts.WorkDir, cmdArgs, stdout)
	case "logs":
		err = cmdLogs(ctx, opts.WorkDir, cmdArgs, stdout)
	case "config":
		err = cmdConfig(opts.WorkDir, cmdArgs, stdin, stdout)
	case "ignore":
		err = cmdIgnore(ctx, opts.WorkDir, cmdArgs, stdout)
	case "stats":
		err = cmdStats(ctx, opts.WorkDir, cmdArgs, stdout)
	case "doctor":
		err = cmdDoctor(ctx, opts.WorkDir, cmdArgs, stdout)
	case "repos":
		err = cmdRepos(ctx, opts.WorkDir, cmdArgs, stdout)
	case "dashboard":
		err = cmdDashboard(ctx, cmdArgs, stdout)
	case "memory":
		err = cmdMemory(ctx, opts.WorkDir, cmdArgs, stdin, stdout)
	case "completion":
		err = cmdCompletion(cmdArgs, stdout)
	case "version", "--version", "-v":
		if len(cmdArgs) == 1 && cmdArgs[0] == "--json" {
			err = writeJSON(stdout, map[string]string{
				"version": Version,
				"go":      runtime.Version(),
				"os":      runtime.GOOS,
				"arch":    runtime.GOARCH,
			})
		} else {
			fmt.Fprintf(stdout, "autogit %s\n", Version)
		}
	case "help", "--help", "-h":
		printUsage(stdout)
	default:
		fmt.Fprintf(stderr, "unknown command: %q\n\n", cmd)
		printUsage(stderr)
		return 2
	}

	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `AutoGit %s — Safe automatic Git add, commit & push runner

Usage:
  autogit <command> [options]

Commands:
  init       Initialize .autogit.json (--force, --preset <name>, --interactive / -i)
  start      Start watching project files (--confirm, --daemon / -d)
  stop       Gracefully stop a running AutoGit watcher
  pause      Temporarily pause automated commits (--for <dur>, --reason <text>)
  resume     Resume automated commits after a pause
  status     Display repository status, branch, remote, and runner state (--json, --files)
  run        Manually execute one cycle (--confirm, --dry-run)
  undo       Safely undo the latest unpushed local commit (keeps file edits)
  sync       Fetch remote, fast-forward if behind, and push if ahead
  history    Show recent commits with [pushed] / [local] status (-n <count>, --grep <text>, --json)
  diff       Show read-only working tree diff summary (--staged)
  logs       Display recent AutoGit activity logs (-n <lines>, --grep <text>, --since <dur|date>, --json)
  stats      Summarize commits, pushes, failures, and skipped files from logs (--json)
  config     Display configuration (--json), validate, reset, or update a setting (config set <key> <value>)
  ignore     Add pattern(s) to .autogitignore (or --list to view)
  doctor     Run preflight health checks for Git, config, remotes, and runner (--json)
  repos      Manage tracked repositories (add, remove, list, start-all, stop-all)
  dashboard  Show live status table across all registered repositories (--refresh <s>, --json)
  memory     Query and manage RepoMemory history (recent, search, top, stats, repos, show, clear, export, import, relocate)
  completion Generate shell tab-completion script (powershell, bash, zsh)
  version    Display AutoGit version
  help       Show this help message
`, Version)
}

func cmdInit(ctx context.Context, workDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	force := fs.Bool("force", false, "overwrite existing .autogit.json")
	preset := fs.String("preset", "", "apply preset defaults: "+strings.Join(config.PresetNames(), ", "))
	interactive := fs.Bool("interactive", false, "prompt interactively for key settings")
	interactiveShort := fs.Bool("i", false, "prompt interactively for key settings")
	if err := fs.Parse(args); err != nil {
		return err
	}

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}

	cfgPath := filepath.Join(workDir, config.DefaultFileName)
	if _, statErr := os.Stat(cfgPath); statErr == nil && !*force {
		return fmt.Errorf("%s already exists (use --force to overwrite)", config.DefaultFileName)
	}

	cfg := config.Default()
	if strings.TrimSpace(*preset) != "" {
		if err := config.ApplyPreset(&cfg, *preset); err != nil {
			return err
		}
	}

	if *interactive || *interactiveShort {
		reader := bufio.NewReader(stdin)
		prompt := func(label, def string) string {
			if def != "" {
				fmt.Fprintf(stdout, "%s [%s]: ", label, def)
			} else {
				fmt.Fprintf(stdout, "%s: ", label)
			}
			line, _ := reader.ReadString('\n')
			line = strings.TrimSpace(line)
			if line == "" {
				return def
			}
			return line
		}

		cfg.Remote = prompt("Git remote", cfg.Remote)
		pb := prompt("Protected branches (comma-separated, blank for none)", strings.Join(cfg.ProtectedBranches, ","))
		if pb != "" {
			_ = config.SetValue(&cfg, "protected_branches", pb)
		} else {
			cfg.ProtectedBranches = nil
		}
		deb := prompt("Debounce seconds", strconv.Itoa(cfg.DebounceSeconds))
		if err := config.SetValue(&cfg, "debounce_seconds", deb); err != nil {
			return err
		}
		ap := prompt("Auto push commits? (true/false)", strconv.FormatBool(cfg.AutoPush))
		if err := config.SetValue(&cfg, "auto_push", ap); err != nil {
			return err
		}
		rc := prompt("Require confirmation before commit? (true/false)", strconv.FormatBool(cfg.RequireConfirmation))
		if err := config.SetValue(&cfg, "require_confirmation", rc); err != nil {
			return err
		}
	}

	if err := cfg.Save(cfgPath); err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Initialized AutoGit configuration at %s\n", cfgPath)
	if *preset != "" {
		fmt.Fprintf(stdout, "Applied preset:  %s\n", *preset)
	}
	fmt.Fprintf(stdout, "Repository root: %s\n", repo.Root)
	if branch, err := repo.CurrentBranch(ctx); err == nil {
		fmt.Fprintf(stdout, "Current branch:  %s\n", branch)
	}
	if remotes, err := repo.Remotes(ctx); err == nil && len(remotes) > 0 {
		fmt.Fprintf(stdout, "Remotes:         %s\n", strings.Join(remotes, ", "))
	} else {
		fmt.Fprintf(stdout, "Remotes:         (none configured — set up a remote or disable auto_push)\n")
	}
	return nil
}

func cmdPause(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("pause", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	forDur := fs.String("for", "", "pause duration (e.g. 15m, 1h); omit to pause until resumed")
	reason := fs.String("reason", "", "optional reason for pausing")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var dur time.Duration
	if strings.TrimSpace(*forDur) != "" {
		var err error
		dur, err = time.ParseDuration(strings.TrimSpace(*forDur))
		if err != nil || dur <= 0 {
			return fmt.Errorf("invalid --for duration %q (examples: 10m, 1h, 30s)", *forDur)
		}
	}

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	gitDir, err := repo.GitDir(ctx)
	if err != nil {
		return err
	}

	if err := runner.SetPaused(gitDir, dur, *reason); err != nil {
		return err
	}
	if dur > 0 {
		fmt.Fprintf(stdout, "AutoGit paused for %s (auto-resumes at %s).\n", dur, time.Now().Add(dur).Format("15:04:05"))
	} else {
		fmt.Fprintln(stdout, "AutoGit paused until 'autogit resume' is run.")
	}
	return nil
}

func cmdResume(ctx context.Context, workDir string, stdout io.Writer) error {
	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	gitDir, err := repo.GitDir(ctx)
	if err != nil {
		return err
	}
	if err := runner.ClearPaused(gitDir); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "AutoGit resumed.")
	return nil
}

func cmdUndo(ctx context.Context, workDir string, stdout io.Writer) error {
	repo, _, cfg, err := loadContext(ctx, workDir)
	if err != nil {
		return err
	}
	branch := strings.TrimSpace(cfg.Branch)
	if branch == "" {
		branch, err = repo.CurrentBranch(ctx)
		if err != nil {
			return err
		}
	}

	res, err := repo.UndoLastCommit(ctx, cfg.Remote, branch)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Undid commit %s: %s\n", res.UndoneHash, res.UndoneSubject)
	fmt.Fprintln(stdout, "Your file edits remain intact in the working tree as unstaged changes.")
	return nil
}

func cmdSync(ctx context.Context, workDir string, stdout io.Writer) error {
	repo, _, cfg, err := loadContext(ctx, workDir)
	if err != nil {
		return err
	}
	branch := strings.TrimSpace(cfg.Branch)
	if branch == "" {
		branch, err = repo.CurrentBranch(ctx)
		if err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.Remote) == "" {
		return errors.New("no remote configured in .autogit.json")
	}

	fmt.Fprintf(stdout, "Fetching %s...\n", cfg.Remote)
	if err := repo.Fetch(ctx, cfg.Remote); err != nil {
		return err
	}

	ahead, behind, hasUpstream, err := repo.AheadBehind(ctx, cfg.Remote, branch)
	if err != nil {
		return err
	}
	if !hasUpstream {
		fmt.Fprintf(stdout, "Remote branch %s/%s does not exist yet.\n", cfg.Remote, branch)
		if repo.HasCommits(ctx) && cfg.AutoPush {
			if err := repo.PushWithRetry(ctx, cfg.Remote, branch, git.PushOptions{MaxRetries: cfg.RetryAttempts}); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Pushed %s to %s/%s.\n", branch, cfg.Remote, branch)
		}
		return nil
	}

	fmt.Fprintf(stdout, "Status vs %s/%s: %d ahead, %d behind\n", cfg.Remote, branch, ahead, behind)
	if ahead == 0 && behind == 0 {
		fmt.Fprintln(stdout, "Already up to date.")
		return nil
	}
	if behind > 0 {
		st, err := repo.Status(ctx)
		if err != nil {
			return err
		}
		if st.HasStaged() {
			return git.ErrUserStagedChanges
		}
		if err := repo.PullFFOnly(ctx, cfg.Remote, branch); err != nil {
			return fmt.Errorf("%w (local commits preserved; pull/merge manually)", err)
		}
		fmt.Fprintf(stdout, "Fast-forwarded %s from %s/%s.\n", branch, cfg.Remote, branch)
	}
	if ahead > 0 && behind == 0 {
		if err := repo.PushWithRetry(ctx, cfg.Remote, branch, git.PushOptions{MaxRetries: cfg.RetryAttempts}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Pushed %d commit(s) to %s/%s.\n", ahead, cfg.Remote, branch)
	}
	return nil
}

func cmdHistory(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 15, "number of recent commits to display")
	grep := fs.String("grep", "", "filter commit subjects containing text (case-insensitive)")
	asJSON := fs.Bool("json", false, "output history as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	remote := "origin"
	branch := ""
	if cfg, cErr := config.Load(filepath.Join(workDir, config.DefaultFileName)); cErr == nil {
		if strings.TrimSpace(cfg.Remote) != "" {
			remote = cfg.Remote
		}
		branch = strings.TrimSpace(cfg.Branch)
	}
	if branch == "" {
		branch, _ = repo.CurrentBranch(ctx)
	}

	entries, err := repo.RecentHistory(ctx, remote, branch, *limit)
	if err != nil {
		return err
	}
	if q := strings.ToLower(strings.TrimSpace(*grep)); q != "" {
		filtered := make([]git.HistoryEntry, 0, len(entries))
		for _, e := range entries {
			if strings.Contains(strings.ToLower(e.Subject), q) {
				filtered = append(filtered, e)
			}
		}
		entries = filtered
	}
	if *asJSON {
		if entries == nil {
			entries = []git.HistoryEntry{}
		}
		return writeJSON(stdout, entries)
	}
	if len(entries) == 0 {
		fmt.Fprintln(stdout, "No commits yet.")
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "HASH\tDATE\tSTATE\tMESSAGE")
	for _, e := range entries {
		state := "[local]"
		if e.Pushed {
			state = "[pushed]"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.Hash, e.Date, state, e.Subject)
	}
	return tw.Flush()
}

func cmdStart(ctx context.Context, workDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	confirm := fs.Bool("confirm", false, "prompt for confirmation before each commit")
	daemon := fs.Bool("daemon", false, "run AutoGit detached in the background")
	daemonShort := fs.Bool("d", false, "run AutoGit detached in the background")
	daemonChild := fs.Bool("daemon-child", false, "internal flag for detached background child")
	if err := fs.Parse(args); err != nil {
		return err
	}

	wantDaemon := *daemon || *daemonShort
	if wantDaemon && *confirm {
		return errors.New("--daemon cannot be combined with --confirm (interactive prompts require a foreground terminal)")
	}

	repo, gitDir, cfg, err := loadContext(ctx, workDir)
	if err != nil {
		return err
	}
	if *confirm {
		cfg.RequireConfirmation = true
	}

	if wantDaemon {
		return startDaemon(workDir, gitDir, stdout)
	}

	if cfg.AutoPush {
		hasRemote, err := repo.HasRemote(ctx, cfg.Remote)
		if err != nil {
			return err
		}
		if !hasRemote && !*daemonChild {
			fmt.Fprintf(stdout, "warning: remote %q is not configured; local commits will be kept until it is added\n", cfg.Remote)
		}
	}

	var consoleOut io.Writer = stdout
	if *daemonChild {
		consoleOut = nil
	}
	lg, err := logger.New(runner.LogFilePath(gitDir), consoleOut)
	if err != nil {
		return err
	}
	defer lg.Close()

	r := runner.New(repo, gitDir, cfg, lg)
	r.Input = stdin
	r.Output = stdout

	if !*daemonChild {
		fmt.Fprintf(stdout, "Watching %s (press Ctrl+C or run 'autogit stop' to exit)...\n", repo.WorkDir)
	}
	return r.Start(ctx)
}

func startDaemon(workDir, gitDir string, stdout io.Writer) error {
	if pid, alive := runner.ReadRunningPID(gitDir); alive {
		return fmt.Errorf("%w (pid %d)", runner.ErrAlreadyRunning, pid)
	}

	stateDir := runner.StateDir(gitDir)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	daemonLogPath := filepath.Join(stateDir, "daemon.log")
	daemonLog, err := os.OpenFile(daemonLogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open daemon log: %w", err)
	}
	defer daemonLog.Close()

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}

	cmd := exec.Command(exe, "start", "--daemon-child")
	cmd.Dir = workDir
	cmd.Stdout = daemonLog
	cmd.Stderr = daemonLog
	cmd.SysProcAttr = detachedSysProcAttr()

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start background process: %w", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if pid, alive := runner.ReadRunningPID(gitDir); alive {
			fmt.Fprintf(stdout, "AutoGit started in background (pid %d). Logs: %s\n", pid, runner.LogFilePath(gitDir))
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}

	fmt.Fprintf(stdout, "AutoGit background process launched (pid %d). Logs: %s\n", cmd.Process.Pid, runner.LogFilePath(gitDir))
	return nil
}

func cmdStop(ctx context.Context, workDir string, stdout io.Writer) error {
	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	gitDir, err := repo.GitDir(ctx)
	if err != nil {
		return err
	}

	pid, alive := runner.ReadRunningPID(gitDir)
	if !alive {
		if pid > 0 {
			_ = os.Remove(runner.PIDFilePath(gitDir))
			fmt.Fprintf(stdout, "AutoGit is not running (cleaned up stale PID %d).\n", pid)
			return nil
		}
		fmt.Fprintln(stdout, "AutoGit is not currently running.")
		return nil
	}

	if err := runner.RequestStop(gitDir); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Sent stop signal to AutoGit (pid %d); waiting for graceful shutdown...\n", pid)

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, stillAlive := runner.ReadRunningPID(gitDir); !stillAlive {
			fmt.Fprintln(stdout, "AutoGit stopped cleanly.")
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("AutoGit (pid %d) did not exit within 10s; it may be finishing a Git operation", pid)
}

func cmdStatus(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "output status as JSON")
	showFiles := fs.Bool("files", false, "include file-by-file working tree breakdown")
	if err := fs.Parse(args); err != nil {
		return err
	}

	gitVer, err := git.CheckGitInstalled(ctx)
	if err != nil {
		return err
	}

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	gitDir, err := repo.GitDir(ctx)
	if err != nil {
		return err
	}

	branch, branchErr := repo.CurrentBranch(ctx)
	if branchErr != nil {
		branch = fmt.Sprintf("(detached/unknown: %v)", branchErr)
	}

	remotes, _ := repo.Remotes(ctx)
	remoteDisplay := "(none)"
	if len(remotes) > 0 {
		remoteDisplay = strings.Join(remotes, ", ")
	}

	st, err := repo.Status(ctx)
	if err != nil {
		return err
	}

	pid, alive := runner.ReadRunningPID(gitDir)
	ps, paused := runner.ReadPauseState(gitDir)
	cfgPath := filepath.Join(workDir, config.DefaultFileName)
	cfg, cfgErr := config.Load(cfgPath)

	if *asJSON {
		type statusFiles struct {
			Staged     []string `json:"staged"`
			Unstaged   []string `json:"unstaged"`
			Untracked  []string `json:"untracked"`
			Conflicted []string `json:"conflicted"`
		}
		var filesPtr *statusFiles
		if *showFiles {
			collectPaths := func(list []git.FileChange) []string {
				out := make([]string, len(list))
				for i, c := range list {
					out[i] = c.Path
				}
				return out
			}
			filesPtr = &statusFiles{
				Staged:     collectPaths(st.Staged),
				Unstaged:   collectPaths(st.Unstaged),
				Untracked:  collectPaths(st.Untracked),
				Conflicted: collectPaths(st.Conflicted),
			}
		}
		doc := struct {
			Version    string       `json:"version"`
			Git        string       `json:"git"`
			Root       string       `json:"root"`
			Branch     string       `json:"branch"`
			Remotes    []string     `json:"remotes"`
			Running    bool         `json:"running"`
			Paused     bool         `json:"paused"`
			PID        int          `json:"pid"`
			Staged     int          `json:"staged"`
			Unstaged   int          `json:"unstaged"`
			Untracked  int          `json:"untracked"`
			Conflicted int          `json:"conflicted"`
			ConfigOK   bool         `json:"config_ok"`
			LogFile    string       `json:"log_file"`
			Files      *statusFiles `json:"files,omitempty"`
		}{
			Version:    Version,
			Git:        gitVer,
			Root:       repo.Root,
			Branch:     branch,
			Remotes:    remotes,
			Running:    alive,
			Paused:     paused,
			PID:        pid,
			Staged:     len(st.Staged),
			Unstaged:   len(st.Unstaged),
			Untracked:  len(st.Untracked),
			Conflicted: len(st.Conflicted),
			ConfigOK:   cfgErr == nil,
			LogFile:    runner.LogFilePath(gitDir),
			Files:      filesPtr,
		}
		return writeJSON(stdout, doc)
	}

	runnerState := "stopped"
	if alive {
		runnerState = fmt.Sprintf("running (pid %d)", pid)
	} else if pid > 0 {
		runnerState = fmt.Sprintf("stopped (stale pid %d)", pid)
	}
	if paused {
		runnerState += " [PAUSED"
		if ps.Until != nil {
			runnerState += " until " + ps.Until.Format("15:04:05")
		}
		if ps.Reason != "" {
			runnerState += ": " + ps.Reason
		}
		runnerState += "]"
	}

	fmt.Fprintf(stdout, "AutoGit %s\n", Version)
	fmt.Fprintf(stdout, "Git:             %s\n", gitVer)
	fmt.Fprintf(stdout, "Repository root: %s\n", repo.Root)
	fmt.Fprintf(stdout, "Current branch:  %s\n", branch)
	fmt.Fprintf(stdout, "Remotes:         %s\n", remoteDisplay)
	fmt.Fprintf(stdout, "Runner state:    %s\n", runnerState)
	fmt.Fprintf(stdout, "Working tree:    %d staged, %d unstaged, %d untracked, %d conflicted\n",
		len(st.Staged), len(st.Unstaged), len(st.Untracked), len(st.Conflicted))

	if st.HasStaged() {
		fmt.Fprintln(stdout, "Note:            Automatic commits will pause while user-staged changes exist in the index.")
	}
	if st.HasConflicts() {
		fmt.Fprintln(stdout, "Note:            Automatic commits will pause until merge conflicts are resolved.")
	}

	if cfgErr == nil {
		fmt.Fprintf(stdout, "Config:          %s (auto_commit=%t, auto_push=%t, confirm=%t, debounce=%ds, max_wait=%ds, remote=%s)\n",
			config.DefaultFileName, cfg.AutoCommit, cfg.AutoPush, cfg.RequireConfirmation, cfg.DebounceSeconds, cfg.MaxWaitSeconds, cfg.Remote)
	} else if errors.Is(cfgErr, os.ErrNotExist) {
		fmt.Fprintf(stdout, "Config:          not initialized (run 'autogit init')\n")
	} else {
		fmt.Fprintf(stdout, "Config:          invalid (%v)\n", cfgErr)
	}

	if extra, err := git.LoadAutoGitIgnore(repo.Root); err == nil && len(extra) > 0 {
		fmt.Fprintf(stdout, "Ignore file:     %s (%d pattern(s))\n", git.AutoGitIgnoreFile, len(extra))
	}

	fmt.Fprintf(stdout, "Log file:        %s\n", runner.LogFilePath(gitDir))
	if *showFiles {
		printGroup := func(label string, list []git.FileChange) {
			if len(list) == 0 {
				return
			}
			fmt.Fprintf(stdout, "  %s (%d):\n", label, len(list))
			for _, ch := range list {
				fmt.Fprintf(stdout, "    - %s\n", ch.Path)
			}
		}
		printGroup("Staged", st.Staged)
		printGroup("Unstaged", st.Unstaged)
		printGroup("Untracked", st.Untracked)
		printGroup("Conflicted", st.Conflicted)
	}
	return nil
}

func cmdRun(ctx context.Context, workDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	confirm := fs.Bool("confirm", false, "prompt for confirmation before committing")
	dryRun := fs.Bool("dry-run", false, "preview eligible files and commit message without modifying Git state")
	if err := fs.Parse(args); err != nil {
		return err
	}

	repo, gitDir, cfg, err := loadContext(ctx, workDir)
	if err != nil {
		return err
	}
	if *confirm {
		cfg.RequireConfirmation = true
	}

	var lg *logger.Logger
	if *dryRun {
		lg = logger.NewConsoleOnly(io.Discard)
	} else {
		lg, err = logger.New(runner.LogFilePath(gitDir), stdout)
		if err != nil {
			return err
		}
		defer lg.Close()
	}

	r := runner.New(repo, gitDir, cfg, lg)
	r.Input = stdin
	r.Output = stdout

	res, err := r.RunOnceWithOptions(ctx, runner.RunOptions{DryRun: *dryRun})
	if err != nil {
		return err
	}

	if *dryRun {
		fmt.Fprintln(stdout, "Dry run preview (no files staged, committed, or pushed):")
		if len(res.StagedFiles) == 0 {
			fmt.Fprintln(stdout, "  Eligible files: (none)")
		} else {
			fmt.Fprintf(stdout, "  Eligible files (%d):\n", len(res.StagedFiles))
			for _, f := range res.StagedFiles {
				fmt.Fprintf(stdout, "    - %s\n", f)
			}
			fmt.Fprintf(stdout, "  Commit message: %s\n", res.CommitMessage)
		}
		if len(res.SkippedSensitive) > 0 {
			fmt.Fprintf(stdout, "  Skipped sensitive (%d): %s\n", len(res.SkippedSensitive), strings.Join(res.SkippedSensitive, ", "))
		}
		if len(res.SkippedLarge) > 0 {
			fmt.Fprintf(stdout, "  Skipped oversized (%d): %s\n", len(res.SkippedLarge), strings.Join(res.SkippedLarge, ", "))
		}
		if len(res.SkippedIgnored) > 0 {
			fmt.Fprintf(stdout, "  Skipped ignored (%d): %s\n", len(res.SkippedIgnored), strings.Join(res.SkippedIgnored, ", "))
		}
		return nil
	}

	if res.Declined {
		fmt.Fprintln(stdout, "Commit cancelled; AutoGit changes were unstaged.")
		return nil
	}
	if res.CommitHash == "" && len(res.StagedFiles) == 0 {
		fmt.Fprintln(stdout, "No eligible changes to commit.")
	}
	return nil
}

func cmdLogs(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	linesCount := fs.Int("n", 50, "number of recent log lines to display")
	grep := fs.String("grep", "", "filter log lines containing text (case-insensitive)")
	since := fs.String("since", "", "filter log lines since duration (e.g. 24h, 7d) or date (YYYY-MM-DD)")
	asJSON := fs.Bool("json", false, "output log lines as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sinceTime, err := parseSinceArg(*since)
	if err != nil {
		return err
	}

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	gitDir, err := repo.GitDir(ctx)
	if err != nil {
		return err
	}

	lines, err := logger.ReadRecent(runner.LogFilePath(gitDir), *linesCount)
	if err != nil {
		return err
	}
	if !sinceTime.IsZero() {
		filtered := make([]string, 0, len(lines))
		for _, line := range lines {
			if len(line) >= 19 {
				if ts, pErr := time.Parse("2006-01-02 15:04:05", line[:19]); pErr == nil && ts.Before(sinceTime.Local()) {
					continue
				}
			}
			filtered = append(filtered, line)
		}
		lines = filtered
	}
	if q := strings.ToLower(strings.TrimSpace(*grep)); q != "" {
		filtered := make([]string, 0, len(lines))
		for _, line := range lines {
			if strings.Contains(strings.ToLower(line), q) {
				filtered = append(filtered, line)
			}
		}
		lines = filtered
	}
	if *asJSON {
		if lines == nil {
			lines = []string{}
		}
		return writeJSON(stdout, lines)
	}
	if len(lines) == 0 {
		fmt.Fprintln(stdout, "No matching AutoGit logs recorded.")
		return nil
	}
	for _, line := range lines {
		fmt.Fprintln(stdout, line)
	}
	return nil
}

func cmdDiff(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	staged := fs.Bool("staged", false, "show staged index diff summary instead of working tree")
	if err := fs.Parse(args); err != nil {
		return err
	}

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	gitArgs := []string{"diff", "--stat"}
	if *staged {
		gitArgs = []string{"diff", "--cached", "--stat"}
	}
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	cmd.Dir = repo.Root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git diff: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		if *staged {
			fmt.Fprintln(stdout, "No staged changes.")
		} else {
			fmt.Fprintln(stdout, "No unstaged changes.")
		}
		return nil
	}
	fmt.Fprintln(stdout, text)
	return nil
}

func cmdConfig(workDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	cfgPath := filepath.Join(workDir, config.DefaultFileName)
	asJSON := false
	if len(args) >= 1 && args[0] == "reset" {
		yes := false
		for _, a := range args[1:] {
			if a == "--yes" || a == "-y" {
				yes = true
			} else {
				return errors.New("usage: autogit config reset [--yes]")
			}
		}
		if !yes {
			fmt.Fprintf(stdout, "Reset %s to default settings? [y/N]: ", cfgPath)
			reader := bufio.NewReader(stdin)
			line, _ := reader.ReadString('\n')
			ans := strings.ToLower(strings.TrimSpace(line))
			if ans != "y" && ans != "yes" {
				fmt.Fprintln(stdout, "Cancelled; configuration unchanged.")
				return nil
			}
		}
		def := config.Default()
		if err := def.Save(cfgPath); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Reset %s to default settings.\n", cfgPath)
		return nil
	} else if len(args) >= 1 && args[0] == "validate" {
		jsonOut := len(args) == 2 && args[1] == "--json"
		if len(args) > 2 || (len(args) == 2 && !jsonOut) {
			return errors.New("usage: autogit config validate [--json]")
		}
		_, err := config.Load(cfgPath)
		if jsonOut {
			_ = writeJSON(stdout, map[string]any{
				"path":  cfgPath,
				"valid": err == nil,
				"error": func() string {
					if err != nil {
						return err.Error()
					}
					return ""
				}(),
			})
			return err
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s is valid.\n", cfgPath)
		return nil
	} else if len(args) == 1 && args[0] == "--json" {
		asJSON = true
	} else if len(args) > 0 {
		if args[0] != "set" || len(args) != 3 {
			return errors.New("usage: autogit config [--json] | autogit config validate [--json] | autogit config set <key> <value>")
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s not found; run 'autogit init' first", config.DefaultFileName)
			}
			return err
		}
		key, val := args[1], args[2]
		if err := config.SetValue(&cfg, key, val); err != nil {
			return err
		}
		if err := cfg.Save(cfgPath); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Updated %s = %s in %s\n", key, val, cfgPath)
		return nil
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg = config.Default()
			if !asJSON {
				fmt.Fprintf(stdout, "%s not found in %s. Showing default settings:\n\n", config.DefaultFileName, workDir)
			}
		} else {
			return err
		}
	} else if !asJSON {
		fmt.Fprintf(stdout, "Configuration loaded from %s:\n\n", cfgPath)
	}

	if asJSON {
		return writeJSON(stdout, cfg)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s\n\nSettings Reference:\n", string(data))
	for _, doc := range config.SettingsDocs() {
		fmt.Fprintf(stdout, "  %-28s %s (default: %s)\n", doc.Key, doc.Description, doc.Default)
	}
	return nil
}

func cmdIgnore(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ignore", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listOnly := fs.Bool("list", false, "list patterns currently in .autogitignore")
	if err := fs.Parse(args); err != nil {
		return err
	}

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	if *listOnly {
		patterns, err := git.LoadAutoGitIgnore(repo.Root)
		if err != nil {
			return err
		}
		if len(patterns) == 0 {
			fmt.Fprintf(stdout, "No patterns in %s.\n", git.AutoGitIgnoreFile)
			return nil
		}
		for _, p := range patterns {
			fmt.Fprintln(stdout, p)
		}
		return nil
	}
	if fs.NArg() == 0 {
		return errors.New("usage: autogit ignore [--list] <pattern> [pattern...]")
	}
	added, err := git.AppendAutoGitIgnore(repo.Root, fs.Args())
	if err != nil {
		return err
	}
	if len(added) == 0 {
		fmt.Fprintf(stdout, "All specified patterns are already in %s.\n", git.AutoGitIgnoreFile)
		return nil
	}
	fmt.Fprintf(stdout, "Added %d pattern(s) to %s: %s\n", len(added), git.AutoGitIgnoreFile, strings.Join(added, ", "))
	return nil
}

func cmdStats(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "output stats as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return err
	}
	gitDir, err := repo.GitDir(ctx)
	if err != nil {
		return err
	}
	stats, err := logger.ComputeStats(runner.LogFilePath(gitDir))
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, stats)
	}
	fmt.Fprintf(stdout, "AutoGit %s Activity Stats (%s)\n\n", Version, repo.Root)
	fmt.Fprintf(stdout, "  Commits created:   %d\n", stats.Commits)
	fmt.Fprintf(stdout, "  Pushes succeeded:  %d\n", stats.Pushes)
	fmt.Fprintf(stdout, "  Push failures:     %d\n", stats.PushFailures)
	fmt.Fprintf(stdout, "  Times paused:      %d\n", stats.Paused)
	fmt.Fprintf(stdout, "  Sensitive skipped: %d\n", stats.SkippedSensitive)
	fmt.Fprintf(stdout, "  Total errors:      %d\n", stats.Errors)
	if stats.LastActivity != "" {
		fmt.Fprintf(stdout, "  Last activity:     %s\n", stats.LastActivity)
	} else {
		fmt.Fprintln(stdout, "  Last activity:     (none yet)")
	}
	return nil
}

func cmdDoctor(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "output doctor results as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	type doctorCheck struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		Detail string `json:"detail"`
	}
	var checks []doctorCheck
	failures := 0
	warnings := 0

	emit := func(status, label, detail string) {
		checks = append(checks, doctorCheck{Name: label, Status: status, Detail: detail})
		if !*asJSON {
			fmt.Fprintf(stdout, "[%s] %-22s %s\n", status, label, detail)
		}
	}
	pass := func(label, detail string) { emit("PASS", label, detail) }
	warn := func(label, detail string) {
		warnings++
		emit("WARN", label, detail)
	}
	fail := func(label, detail string) {
		failures++
		emit("FAIL", label, detail)
	}
	finish := func() error {
		if *asJSON {
			_ = writeJSON(stdout, struct {
				Version  string        `json:"version"`
				Checks   []doctorCheck `json:"checks"`
				Failures int           `json:"failures"`
				Warnings int           `json:"warnings"`
			}{
				Version:  Version,
				Checks:   checks,
				Failures: failures,
				Warnings: warnings,
			})
		} else {
			fmt.Fprintf(stdout, "\nSummary: %d failure(s), %d warning(s)\n", failures, warnings)
		}
		if failures > 0 {
			return fmt.Errorf("doctor found %d failure(s)", failures)
		}
		return nil
	}

	if !*asJSON {
		fmt.Fprintf(stdout, "AutoGit %s Doctor\n\n", Version)
	}

	gitVer, err := git.CheckGitInstalled(ctx)
	if err != nil {
		fail("Git installed", err.Error())
		return finish()
	}
	pass("Git installed", gitVer)

	repo, err := git.Open(ctx, workDir)
	if err != nil {
		fail("Git repository", err.Error())
		return finish()
	}
	pass("Git repository", repo.Root)

	userName, _ := repo.ConfigValue(ctx, "user.name")
	userEmail, _ := repo.ConfigValue(ctx, "user.email")
	if userName != "" && userEmail != "" {
		pass("Git identity", fmt.Sprintf("%s <%s>", userName, userEmail))
	} else {
		warn("Git identity", "user.name or user.email is not configured; commits may fail")
	}

	cfgPath := filepath.Join(workDir, config.DefaultFileName)
	cfg, cfgErr := config.Load(cfgPath)
	if cfgErr != nil {
		if errors.Is(cfgErr, os.ErrNotExist) {
			warn("Configuration", fmt.Sprintf("%s not found (run 'autogit init')", config.DefaultFileName))
		} else {
			fail("Configuration", cfgErr.Error())
		}
		cfg = config.Default()
	} else {
		pass("Configuration", fmt.Sprintf("%s is valid", config.DefaultFileName))
	}

	branch, bErr := repo.CurrentBranch(ctx)
	if bErr != nil {
		warn("Current branch", bErr.Error())
	} else if git.IsProtectedBranch(branch, cfg.ProtectedBranches) {
		warn("Current branch", fmt.Sprintf("%s (protected — automated commits paused)", branch))
	} else {
		pass("Current branch", branch)
	}

	if cfg.AutoPush {
		if hasRemote, rErr := repo.HasRemote(ctx, cfg.Remote); rErr == nil && hasRemote {
			pass("Remote configured", cfg.Remote)
		} else {
			warn("Remote configured", fmt.Sprintf("remote %q not found; local commits will be kept", cfg.Remote))
		}
	} else {
		pass("Remote configured", "auto_push disabled")
	}

	if extra, iErr := git.LoadAutoGitIgnore(repo.Root); iErr != nil {
		warn(".autogitignore", iErr.Error())
	} else if len(extra) > 0 {
		pass(".autogitignore", fmt.Sprintf("%d pattern(s) loaded", len(extra)))
	} else {
		pass(".autogitignore", "not present (optional)")
	}

	if st, sErr := repo.Status(ctx); sErr == nil {
		switch {
		case st.HasConflicts():
			warn("Working tree", fmt.Sprintf("%d conflict(s) detected; AutoGit will pause", len(st.Conflicted)))
		case st.HasStaged():
			warn("Working tree", fmt.Sprintf("%d user-staged file(s) detected; AutoGit will pause", len(st.Staged)))
		default:
			pass("Working tree", fmt.Sprintf("%d unstaged, %d untracked", len(st.Unstaged), len(st.Untracked)))
		}
	}

	if gitDir, gErr := repo.GitDir(ctx); gErr == nil {
		pid, alive := runner.ReadRunningPID(gitDir)
		if alive {
			pass("Runner lock", fmt.Sprintf("running (pid %d)", pid))
		} else if pid > 0 {
			warn("Runner lock", fmt.Sprintf("stale PID file (%d); run 'autogit stop' to clean up", pid))
		} else {
			pass("Runner lock", "stopped")
		}
	}

	if dbPath, mErr := memory.ResolveDBPath(cfg.Memory.Storage.Path); mErr != nil {
		warn("RepoMemory", mErr.Error())
	} else if _, statErr := os.Stat(dbPath); os.IsNotExist(statErr) {
		pass("RepoMemory", "not initialized (optional)")
	} else if statErr != nil {
		warn("RepoMemory", statErr.Error())
	} else if store, openErr := memory.Open(dbPath); openErr != nil {
		warn("RepoMemory", fmt.Sprintf("failed to open DB: %v", openErr))
	} else {
		ok, detail, chkErr := store.CheckIntegrity(ctx)
		fts := store.FTS5Enabled()
		_ = store.Close()
		paused := false
		if pausePath, pErr := memory.DefaultPauseFilePath(); pErr == nil {
			_, paused = memory.ReadPauseState(pausePath)
		}
		switch {
		case chkErr != nil:
			warn("RepoMemory", fmt.Sprintf("integrity check error: %v", chkErr))
		case !ok:
			warn("RepoMemory", fmt.Sprintf("integrity check failed: %s", detail))
		default:
			pass("RepoMemory", fmt.Sprintf("healthy (fts5=%v, paused=%v)", fts, paused))
		}
	}

	return finish()
}

func cmdRepos(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: autogit repos <add|remove|list|start-all|stop-all> [path]")
	}
	storePath, err := registry.DefaultStorePath()
	if err != nil {
		return err
	}
	reg, err := registry.Load(storePath)
	if err != nil {
		return err
	}

	sub := args[0]
	target := workDir
	if len(args) > 1 {
		target = args[1]
	}

	switch sub {
	case "add":
		repo, err := git.Open(ctx, target)
		if err != nil {
			return err
		}
		added, err := reg.Add(repo.Root)
		if err != nil {
			return err
		}
		if err := reg.Save(storePath); err != nil {
			return err
		}
		if added {
			fmt.Fprintf(stdout, "Registered repository: %s\n", repo.Root)
		} else {
			fmt.Fprintf(stdout, "Repository already registered: %s\n", repo.Root)
		}
		return nil

	case "remove":
		absTarget, err := filepath.Abs(target)
		if err != nil {
			return err
		}
		removed, err := reg.Remove(absTarget)
		if err != nil {
			return err
		}
		if err := reg.Save(storePath); err != nil {
			return err
		}
		if removed {
			fmt.Fprintf(stdout, "Removed repository: %s\n", absTarget)
		} else {
			fmt.Fprintf(stdout, "Repository was not registered: %s\n", absTarget)
		}
		return nil

	case "list":
		repos := reg.List()
		if len(repos) == 0 {
			fmt.Fprintln(stdout, "No repositories registered. Use 'autogit repos add [path]'.")
			return nil
		}
		for _, p := range repos {
			fmt.Fprintln(stdout, p)
		}
		return nil

	case "start-all":
		repos := reg.List()
		if len(repos) == 0 {
			fmt.Fprintln(stdout, "No repositories registered.")
			return nil
		}
		var errs []error
		for _, p := range repos {
			fmt.Fprintf(stdout, "Starting %s...\n", p)
			if err := cmdStart(ctx, p, []string{"--daemon"}, os.Stdin, stdout); err != nil {
				fmt.Fprintf(stdout, "  skipped/error: %v\n", err)
				errs = append(errs, fmt.Errorf("%s: %w", p, err))
			}
		}
		return errors.Join(errs...)

	case "stop-all":
		repos := reg.List()
		if len(repos) == 0 {
			fmt.Fprintln(stdout, "No repositories registered.")
			return nil
		}
		var errs []error
		for _, p := range repos {
			fmt.Fprintf(stdout, "Stopping %s...\n", p)
			if err := cmdStop(ctx, p, stdout); err != nil {
				fmt.Fprintf(stdout, "  error: %v\n", err)
				errs = append(errs, fmt.Errorf("%s: %w", p, err))
			}
		}
		return errors.Join(errs...)

	default:
		return fmt.Errorf("unknown repos subcommand %q (expected add, remove, list, start-all, or stop-all)", sub)
	}
}

func cmdDashboard(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	refresh := fs.Int("refresh", 0, "refresh interval in seconds (0 prints once)")
	asJSON := fs.Bool("json", false, "output dashboard statuses as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *refresh < 0 {
		return fmt.Errorf("refresh must be >= 0, got %d", *refresh)
	}
	if *asJSON && *refresh > 0 {
		return errors.New("--json cannot be combined with --refresh")
	}

	storePath, err := registry.DefaultStorePath()
	if err != nil {
		return err
	}
	reg, err := registry.Load(storePath)
	if err != nil {
		return err
	}

	if *asJSON {
		statuses := registry.InspectAll(ctx, reg.List())
		if statuses == nil {
			statuses = []registry.RepoStatus{}
		}
		return writeJSON(stdout, statuses)
	}

	render := func() {
		repos := reg.List()
		if len(repos) == 0 {
			fmt.Fprintln(stdout, "AutoGit Dashboard — no repositories registered.")
			fmt.Fprintln(stdout, "Add one with: autogit repos add [path]")
			return
		}
		statuses := registry.InspectAll(ctx, repos)
		fmt.Fprintf(stdout, "AutoGit %s Dashboard (%s)\n\n", Version, time.Now().Format("2006-01-02 15:04:05"))

		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "REPO\tBRANCH\tSTATE\tCHANGES (S/U/?/!)\tCONFIG\tLAST ACTIVITY")
		for _, s := range statuses {
			if !s.Valid {
				fmt.Fprintf(tw, "%s\t-\tinvalid\t-\t-\t%s\n", s.Name, s.Error)
				continue
			}
			state := "stopped"
			if s.Running {
				state = fmt.Sprintf("running(%d)", s.PID)
			}
			if s.Paused {
				state += "[paused]"
			}
			cfgState := "missing"
			if s.ConfigOK {
				cfgState = "ok"
			}
			last := s.LastLog
			if len(last) > 60 {
				last = last[:57] + "..."
			}
			if last == "" {
				last = "-"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d/%d/%d/%d\t%s\t%s\n",
				s.Name, s.Branch, state, s.Staged, s.Unstaged, s.Untracked, s.Conflicted, cfgState, last)
		}
		_ = tw.Flush()
	}

	render()
	if *refresh == 0 {
		return nil
	}

	runCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ticker := time.NewTicker(time.Duration(*refresh) * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-runCtx.Done():
			return nil
		case <-ticker.C:
			fmt.Fprintln(stdout)
			render()
		}
	}
}

func loadContext(ctx context.Context, workDir string) (*git.Repository, string, config.Config, error) {
	repo, err := git.Open(ctx, workDir)
	if err != nil {
		return nil, "", config.Config{}, err
	}
	gitDir, err := repo.GitDir(ctx)
	if err != nil {
		return nil, "", config.Config{}, err
	}

	cfgPath := filepath.Join(workDir, config.DefaultFileName)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", config.Config{}, fmt.Errorf("%s not found; run 'autogit init' first", config.DefaultFileName)
		}
		return nil, "", config.Config{}, err
	}

	if extra, err := git.LoadAutoGitIgnore(repo.Root); err == nil && len(extra) > 0 {
		cfg.Ignore = git.MergeIgnorePatterns(cfg.Ignore, extra)
	}
	return repo, gitDir, cfg, nil
}

func defaultWriter(w, fallback io.Writer) io.Writer {
	if w != nil {
		return w
	}
	return fallback
}
