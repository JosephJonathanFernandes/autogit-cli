package cli

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"autogit/internal/config"
	"autogit/internal/memory"
	"autogit/internal/shell"
)

func cmdMemory(ctx context.Context, workDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		printMemoryUsage(stdout)
		return nil
	}

	sub := args[0]
	subArgs := args[1:]

	switch sub {
	case "recent":
		return cmdMemoryRecent(ctx, workDir, subArgs, stdout)
	case "failed":
		return cmdMemoryFailed(ctx, workDir, subArgs, stdout)
	case "search":
		return cmdMemorySearch(ctx, workDir, subArgs, stdout)
	case "top":
		return cmdMemoryTop(ctx, workDir, subArgs, stdout)
	case "stats":
		return cmdMemoryStats(ctx, workDir, subArgs, stdout)
	case "repos":
		return cmdMemoryRepos(ctx, workDir, subArgs, stdout)
	case "show":
		return cmdMemoryShow(ctx, workDir, subArgs, stdout)
	case "pick":
		return cmdMemoryPick(ctx, workDir, subArgs, stdin, stdout)
	case "pin":
		return cmdMemoryPin(ctx, workDir, subArgs, stdout)
	case "unpin":
		return cmdMemoryUnpin(ctx, workDir, subArgs, stdout)
	case "pins":
		return cmdMemoryPins(ctx, workDir, subArgs, stdout)
	case "sessions":
		return cmdMemorySessions(ctx, workDir, subArgs, stdout)
	case "branches":
		return cmdMemoryBranches(ctx, workDir, subArgs, stdout)
	case "insights":
		return cmdMemoryInsights(ctx, workDir, subArgs, stdout)
	case "trends":
		return cmdMemoryTrends(ctx, workDir, subArgs, stdout)
	case "compact":
		return cmdMemoryCompact(ctx, workDir, subArgs, stdout)
	case "overview":
		return cmdMemoryOverview(ctx, workDir, subArgs, stdout)
	case "privacy-test":
		return cmdMemoryPrivacyTest(ctx, workDir, subArgs, stdout)
	case "gc":
		return cmdMemoryGC(ctx, workDir, subArgs, stdin, stdout)
	case "clear":
		return cmdMemoryClear(ctx, workDir, subArgs, stdin, stdout)
	case "export":
		return cmdMemoryExport(ctx, workDir, subArgs, stdout)
	case "import":
		return cmdMemoryImport(ctx, workDir, subArgs, stdout)
	case "relocate":
		return cmdMemoryRelocate(ctx, workDir, subArgs, stdout)
	case "workflows", "workflow":
		return cmdMemoryWorkflows(ctx, workDir, subArgs, stdout)
	case "pause":
		return cmdMemoryPause(subArgs, stdout)
	case "resume":
		return cmdMemoryResume(stdout)
	case "prune":
		return cmdMemoryPrune(ctx, workDir, subArgs, stdout)
	case "check":
		return cmdMemoryCheck(ctx, workDir, subArgs, stdout)
	case "install-shell":
		return cmdMemoryInstallShell(subArgs, stdout)
	case "uninstall-shell":
		return cmdMemoryUninstallShell(subArgs, stdout)
	case "shell-status":
		return cmdMemoryShellStatus(subArgs, stdout)
	case "capture":
		return cmdMemoryCapture(ctx, workDir, subArgs)
	case "help", "--help", "-h":
		printMemoryUsage(stdout)
		return nil
	default:
		return fmt.Errorf("unknown memory subcommand %q (expected recent, failed, search, top, stats, repos, show, pick, pin, unpin, pins, sessions, branches, insights, trends, compact, overview, privacy-test, gc, clear, export, import, relocate, workflows, pause, resume, prune, check, install-shell, uninstall-shell, shell-status, capture)", sub)
	}
}

func printMemoryUsage(w io.Writer) {
	fmt.Fprintf(w, `RepoMemory (optional local command history)

Usage:
  autogit memory <subcommand> [options]

Query & Management Subcommands:
  recent            Show recent commands for the current repo (-n, --success, --branch, --since, --repo)
  failed            Show recent failed commands (exit != 0) for the current repo (-n, --branch, --since, --repo, --json)
  search <query>    Search commands in the current repo (-n, --success, --branch, --since, --repo | --all-repos, --rank, --nl)
  top               Show most frequent commands in the current repo (-n, --success, --branch, --since, --repo)
  stats             Show command statistics for the current repo (--repo, --json)
  repos             List all repositories tracked by RepoMemory (--json)
  show <id>         Show full details for a single command ID (--repo, --json)
  pick              Interactively pick a recent or pinned command to print (--pins, -n, --repo)
  pin <id>          Bookmark a command inside the current repo (--label, --note, --repo)
  unpin <id>        Remove a command bookmark (--repo)
  pins              List bookmarked commands for the current repo (--repo, --json)
  sessions          List terminal sessions for the current repo (-n, --repo, --json)
  branches          List Git branches seen in command history (--repo, --json)
  insights          Show slowest commands, failure hotspots, and active hours (--repo, -n, --json)
  trends            Show daily command activity breakdown (--days <n>, --repo, --json)
  compact           Checkpoint WAL, VACUUM, and optimize memory.db (--json)
  overview          Show global RepoMemory summary across all tracked repositories (-n, --json)
  privacy-test <cmd> Dry-run secret redaction and exclusion rules without storing (--json)
  gc                Remove tracked repository records whose directories no longer exist (--dry-run, --yes, --json)
  clear             Delete stored commands for the current repo (--repo, --yes / -y)
  export            Export repository history (--repo, --format json|text, --limit, --out, --preview)
  import <file>     Import commands from a JSON export into the current repo (--repo <path>)
  relocate          Inspect relocation candidates or move a repo record (--candidates, --id <id>, --to <path>)
  workflows         Discover recurring sequences and manage named workflows (discover, list, show, create, rename, delete)
  pause             Pause RepoMemory command capture (--for <dur>, --reason <text>)
  resume            Resume RepoMemory command capture after a pause
  prune             Delete commands older than N days (--days <n>, --repo <name-or-path>)
  check             Check SQLite DB integrity, schema, FTS5, and pause state (--rebuild-fts, --repair)

Shell Integration Subcommands:
  install-shell     Install shell capture hook (--shell powershell|bash|zsh, --profile, --binary)
  uninstall-shell   Safely remove shell capture hook (--shell powershell|bash|zsh, --profile)
  shell-status      Show shell hook installation and pause status (--shell powershell|bash|zsh, --profile)
  capture           Internal command used by shell hooks to ingest a completed command
  help              Show this help message
`)
}

func cmdMemoryRecent(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory recent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 20, "maximum commands to show")
	limitLong := fs.Int("limit", 20, "maximum commands to show")
	successOnly := fs.Bool("success", false, "show only commands with exit code 0")
	branch := fs.String("branch", "", "filter by Git branch")
	session := fs.String("session", "", "filter by session ID")
	since := fs.String("since", "", "filter commands since duration (e.g. 24h, 7d) or date (YYYY-MM-DD)")
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"n": true, "limit": true, "branch": true, "session": true, "since": true, "repo": true})); err != nil {
		return err
	}
	sinceTime, err := parseSinceArg(*since)
	if err != nil {
		return err
	}
	effLimit := resolveLimit(*limit, *limitLong, fs)

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, []memory.Command{})
		}
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	cmds, err := store.RecentCommands(ctx, repo.ID, memory.ListOptions{
		Limit:       effLimit,
		SuccessOnly: *successOnly,
		Branch:      *branch,
		SessionID:   *session,
		Since:       sinceTime,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		if cmds == nil {
			cmds = []memory.Command{}
		}
		return writeJSON(stdout, cmds)
	}
	if len(cmds) == 0 {
		fmt.Fprintf(stdout, "No matching commands found in %s.\n", repo.DisplayName)
		return nil
	}
	return writeCommandTable(stdout, cmds)
}

func cmdMemoryFailed(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory failed", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 20, "maximum commands to show")
	limitLong := fs.Int("limit", 20, "maximum commands to show")
	branch := fs.String("branch", "", "filter by Git branch")
	since := fs.String("since", "", "filter commands since duration (e.g. 24h, 7d) or date (YYYY-MM-DD)")
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"n": true, "limit": true, "branch": true, "since": true, "repo": true})); err != nil {
		return err
	}
	sinceTime, err := parseSinceArg(*since)
	if err != nil {
		return err
	}
	effLimit := resolveLimit(*limit, *limitLong, fs)

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, []memory.Command{})
		}
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	cmds, err := store.RecentCommands(ctx, repo.ID, memory.ListOptions{
		Limit:      effLimit,
		FailedOnly: true,
		Branch:     *branch,
		Since:      sinceTime,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		if cmds == nil {
			cmds = []memory.Command{}
		}
		return writeJSON(stdout, cmds)
	}
	if len(cmds) == 0 {
		fmt.Fprintf(stdout, "No failed commands found in %s.\n", repo.DisplayName)
		return nil
	}
	return writeCommandTable(stdout, cmds)
}

func cmdMemorySearch(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory search", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 20, "maximum commands to show")
	limitLong := fs.Int("limit", 20, "maximum commands to show")
	successOnly := fs.Bool("success", false, "show only commands with exit code 0")
	branch := fs.String("branch", "", "filter by Git branch")
	since := fs.String("since", "", "filter commands since duration (e.g. 24h, 7d) or date (YYYY-MM-DD)")
	repoSel := fs.String("repo", "", "target repository name or path")
	allRepos := fs.Bool("all-repos", false, "explicitly search across all tracked repositories")
	rank := fs.Bool("rank", false, "rank matches by relevance, frequency, success, and recency")
	nl := fs.Bool("nl", false, "expand natural-language query terms locally and rank results")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"n": true, "limit": true, "branch": true, "since": true, "repo": true})); err != nil {
		return err
	}
	sinceTime, err := parseSinceArg(*since)
	if err != nil {
		return err
	}
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		return errors.New("usage: autogit memory search <query> [-n <count>] [--success] [--branch <name>] [--since <dur|date>] [--repo <name-or-path> | --all-repos] [--rank] [--nl] [--json]")
	}
	if *allRepos && strings.TrimSpace(*repoSel) != "" {
		return errors.New("cannot combine --all-repos and --repo")
	}
	effLimit := resolveLimit(*limit, *limitLong, fs)

	if *allRepos {
		store, err := openMemoryStore(workDir)
		if err != nil {
			return err
		}
		defer store.Close()
		matches, err := store.SearchAllRepositories(ctx, memory.SearchOptions{
			Query:           query,
			Limit:           effLimit,
			SuccessOnly:     *successOnly,
			Branch:          *branch,
			Since:           sinceTime,
			Rank:            *rank,
			NaturalLanguage: *nl,
		})
		if err != nil {
			return err
		}
		if *asJSON {
			if matches == nil {
				matches = []memory.GlobalCommandMatch{}
			}
			return writeJSON(stdout, matches)
		}
		if len(matches) == 0 {
			fmt.Fprintf(stdout, "No commands matching %q found across tracked repositories.\n", query)
			return nil
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "REPO\tID\tTIME\tEXIT\tCOMMAND")
		for _, m := range matches {
			ts := "-"
			if !m.Command.Timestamp.IsZero() {
				ts = m.Command.Timestamp.Local().Format("2006-01-02 15:04")
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\t%d\t%s\n", m.RepoName, m.Command.ID, ts, m.Command.ExitCode, summarizeCommand(m.Command.Command, 75))
		}
		return tw.Flush()
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, []memory.Command{})
		}
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	cmds, err := store.SearchCommands(ctx, repo.ID, memory.SearchOptions{
		Query:           query,
		Limit:           effLimit,
		SuccessOnly:     *successOnly,
		Branch:          *branch,
		Since:           sinceTime,
		Rank:            *rank,
		NaturalLanguage: *nl,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		if cmds == nil {
			cmds = []memory.Command{}
		}
		return writeJSON(stdout, cmds)
	}
	if len(cmds) == 0 {
		fmt.Fprintf(stdout, "No commands matching %q found in %s.\n", query, repo.DisplayName)
		return nil
	}
	return writeCommandTable(stdout, cmds)
}

func cmdMemoryTop(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory top", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 15, "maximum commands to show")
	limitLong := fs.Int("limit", 15, "maximum commands to show")
	successOnly := fs.Bool("success", false, "count only commands with exit code 0")
	branch := fs.String("branch", "", "filter by Git branch")
	since := fs.String("since", "", "filter commands since duration (e.g. 24h, 7d) or date (YYYY-MM-DD)")
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"n": true, "limit": true, "branch": true, "since": true, "repo": true})); err != nil {
		return err
	}
	sinceTime, err := parseSinceArg(*since)
	if err != nil {
		return err
	}
	effLimit := resolveLimit(*limit, *limitLong, fs)

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, []memory.TopCommand{})
		}
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	tops, err := store.TopCommands(ctx, repo.ID, memory.ListOptions{
		Limit:       effLimit,
		SuccessOnly: *successOnly,
		Branch:      *branch,
		Since:       sinceTime,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		if tops == nil {
			tops = []memory.TopCommand{}
		}
		return writeJSON(stdout, tops)
	}
	if len(tops) == 0 {
		fmt.Fprintf(stdout, "No commands found in %s.\n", repo.DisplayName)
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "COUNT\tOK\tFAIL\tAVG(ms)\tCOMMAND")
	for _, tc := range tops {
		fmt.Fprintf(tw, "%d\t%d\t%d\t%d\t%s\n", tc.Count, tc.SuccessCount, tc.FailureCount, tc.AvgDurationMS, summarizeCommand(tc.Command, 90))
	}
	return tw.Flush()
}

func cmdMemoryBranches(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory branches", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, []memory.BranchSummary{})
		}
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	branches, err := store.ListBranchSummaries(ctx, repo.ID)
	if err != nil {
		return err
	}
	if *asJSON {
		if branches == nil {
			branches = []memory.BranchSummary{}
		}
		return writeJSON(stdout, branches)
	}
	if len(branches) == 0 {
		fmt.Fprintf(stdout, "No branch history recorded in %s.\n", repo.DisplayName)
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "BRANCH\tCMDS\tOK\tFAIL\tLAST ACTIVITY")
	for _, b := range branches {
		last := "-"
		if !b.LastCommandAt.IsZero() {
			last = b.LastCommandAt.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\n", b.Branch, b.CommandCount, b.SuccessCount, b.FailureCount, last)
	}
	return tw.Flush()
}

func cmdMemoryStats(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory stats", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, map[string]any{})
		}
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	stats, err := store.RepositoryStats(ctx, repo.ID)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, stats)
	}

	fmt.Fprintf(stdout, "Repository:      %s\n", stats.Repository.DisplayName)
	fmt.Fprintf(stdout, "Root path:       %s\n", stats.Repository.RootPath)
	fmt.Fprintf(stdout, "Total commands:  %d\n", stats.TotalCommands)
	fmt.Fprintf(stdout, "Successful:      %d\n", stats.SuccessCount)
	fmt.Fprintf(stdout, "Failed:          %d\n", stats.FailureCount)
	fmt.Fprintf(stdout, "Unique commands: %d\n", stats.UniqueCommands)
	fmt.Fprintf(stdout, "Sessions:        %d\n", stats.SessionCount)
	if !stats.FirstCommandAt.IsZero() {
		fmt.Fprintf(stdout, "First seen:      %s\n", stats.FirstCommandAt.Local().Format("2006-01-02 15:04:05"))
	}
	if !stats.LastCommandAt.IsZero() {
		fmt.Fprintf(stdout, "Last command:    %s\n", stats.LastCommandAt.Local().Format("2006-01-02 15:04:05"))
	}
	if len(stats.TopBranches) > 0 {
		fmt.Fprintln(stdout, "Top branches:")
		for _, bs := range stats.TopBranches {
			fmt.Fprintf(stdout, "  - %s (%d)\n", bs.Branch, bs.Count)
		}
	}
	return nil
}

func cmdMemoryRepos(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory repos", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	store, err := openMemoryStore(workDir)
	if err != nil {
		return err
	}
	defer store.Close()

	summaries, err := store.ListRepositorySummaries(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		if summaries == nil {
			summaries = []memory.RepoSummary{}
		}
		return writeJSON(stdout, summaries)
	}
	if len(summaries) == 0 {
		fmt.Fprintln(stdout, "No repositories tracked by RepoMemory yet.")
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tCOMMANDS\tLAST SEEN\tROOT PATH")
	for _, s := range summaries {
		last := "-"
		if !s.Repository.LastSeen.IsZero() {
			last = s.Repository.LastSeen.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "%d\t%s\t%d\t%s\t%s\n", s.Repository.ID, s.Repository.DisplayName, s.CommandCount, last, s.Repository.RootPath)
	}
	return tw.Flush()
}

func cmdMemoryShow(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory show", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: autogit memory show <id> [--repo <name-or-path>] [--json]")
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid command ID %q", fs.Arg(0))
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		return fmt.Errorf("%w: command %d in current repository", memory.ErrNotFound, id)
	}

	c, err := store.GetCommandByID(ctx, repo.ID, id)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, c)
	}

	fmt.Fprintf(stdout, "ID:        %d\n", c.ID)
	fmt.Fprintf(stdout, "Repo:      %s (%s)\n", repo.DisplayName, repo.RootPath)
	fmt.Fprintf(stdout, "Branch:    %s\n", c.Branch)
	fmt.Fprintf(stdout, "Cwd:       %s\n", c.Cwd)
	fmt.Fprintf(stdout, "Exit code: %d\n", c.ExitCode)
	fmt.Fprintf(stdout, "Duration:  %dms\n", c.DurationMS)
	fmt.Fprintf(stdout, "Timestamp: %s\n", c.Timestamp.Local().Format(time.RFC3339))
	if c.SessionID != "" {
		fmt.Fprintf(stdout, "Session:   %s\n", c.SessionID)
	}
	if c.Source != "" {
		fmt.Fprintf(stdout, "Source:    %s\n", c.Source)
	}
	fmt.Fprintln(stdout, "Command:")
	fmt.Fprintln(stdout, c.Command)
	return nil
}

func cmdMemoryPick(ctx context.Context, workDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory pick", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 15, "maximum commands to list")
	pinsOnly := fs.Bool("pins", false, "pick from pinned commands instead of recent history")
	repoSel := fs.String("repo", "", "target repository name or path")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"n": true, "repo": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	var choices []memory.Command
	if *pinsOnly {
		pins, err := store.ListPinnedCommands(ctx, repo.ID)
		if err != nil {
			return err
		}
		for _, p := range pins {
			choices = append(choices, p.Command)
		}
	} else {
		cmds, err := store.RecentCommands(ctx, repo.ID, memory.ListOptions{Limit: *limit})
		if err != nil {
			return err
		}
		choices = cmds
	}

	if len(choices) == 0 {
		fmt.Fprintf(stdout, "No commands available to pick in %s.\n", repo.DisplayName)
		return nil
	}

	for i, c := range choices {
		fmt.Fprintf(stdout, "%2d) [exit=%d] %s\n", i+1, c.ExitCode, summarizeCommand(c.Command, 80))
	}
	fmt.Fprintf(stdout, "Select [1-%d] (or q to cancel): ", len(choices))
	reader := bufio.NewReader(stdin)
	line, _ := reader.ReadString('\n')
	ans := strings.TrimSpace(line)
	if ans == "" || strings.EqualFold(ans, "q") {
		return nil
	}
	idx, err := strconv.Atoi(ans)
	if err != nil || idx < 1 || idx > len(choices) {
		return fmt.Errorf("invalid selection %q", ans)
	}
	fmt.Fprintln(stdout, choices[idx-1].Command)
	return nil
}

func cmdMemoryPin(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory pin", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	label := fs.String("label", "", "short label for the pinned command")
	note := fs.String("note", "", "optional note describing the command")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true, "label": true, "note": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: autogit memory pin <id> [--label <text>] [--note <text>] [--repo <name-or-path>]")
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid command ID %q", fs.Arg(0))
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		return fmt.Errorf("%w: command %d in current repository", memory.ErrNotFound, id)
	}

	pin, err := store.PinCommand(ctx, repo.ID, id, *label, *note)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Pinned command %d in %s", pin.CommandID, repo.DisplayName)
	if pin.Label != "" {
		fmt.Fprintf(stdout, " [%s]", pin.Label)
	}
	fmt.Fprintf(stdout, ": %s\n", summarizeCommand(pin.Command.Command, 80))
	return nil
}

func cmdMemoryUnpin(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory unpin", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: autogit memory unpin <id> [--repo <name-or-path>]")
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid command ID %q", fs.Arg(0))
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		return fmt.Errorf("%w: pinned command %d in current repository", memory.ErrNotFound, id)
	}

	if err := store.UnpinCommand(ctx, repo.ID, id); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Unpinned command %d from %s.\n", id, repo.DisplayName)
	return nil
}

func cmdMemoryPins(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory pins", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, []memory.PinnedCommand{})
		}
		fmt.Fprintln(stdout, "No pinned commands for this repository yet.")
		return nil
	}

	pins, err := store.ListPinnedCommands(ctx, repo.ID)
	if err != nil {
		return err
	}
	if *asJSON {
		if pins == nil {
			pins = []memory.PinnedCommand{}
		}
		return writeJSON(stdout, pins)
	}
	if len(pins) == 0 {
		fmt.Fprintf(stdout, "No pinned commands in %s.\n", repo.DisplayName)
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "CMD ID\tLABEL\tNOTE\tCOMMAND")
	for _, p := range pins {
		lbl := p.Label
		if lbl == "" {
			lbl = "-"
		}
		note := p.Note
		if note == "" {
			note = "-"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", p.CommandID, lbl, note, summarizeCommand(p.Command.Command, 80))
	}
	return tw.Flush()
}

func cmdMemorySessions(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory sessions", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 20, "maximum sessions to show")
	limitLong := fs.Int("limit", 20, "maximum sessions to show")
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"n": true, "limit": true, "repo": true})); err != nil {
		return err
	}
	effLimit := resolveLimit(*limit, *limitLong, fs)

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, []memory.SessionSummary{})
		}
		fmt.Fprintln(stdout, "No recorded sessions for this repository yet.")
		return nil
	}

	sessions, err := store.ListSessions(ctx, repo.ID, effLimit)
	if err != nil {
		return err
	}
	if *asJSON {
		if sessions == nil {
			sessions = []memory.SessionSummary{}
		}
		return writeJSON(stdout, sessions)
	}
	if len(sessions) == 0 {
		fmt.Fprintf(stdout, "No recorded sessions in %s.\n", repo.DisplayName)
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tSHELL\tCMDS\tOK\tFAIL\tLAST ACTIVITY")
	for _, s := range sessions {
		sh := s.Shell
		if sh == "" {
			sh = "-"
		}
		last := "-"
		if !s.LastCommandAt.IsZero() {
			last = s.LastCommandAt.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%s\n", s.SessionID, sh, s.CommandCount, s.SuccessCount, s.FailureCount, last)
	}
	return tw.Flush()
}

func writeJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal JSON output: %w", err)
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}

func cmdMemoryClear(ctx context.Context, workDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory clear", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	yes := fs.Bool("yes", false, "skip confirmation prompt")
	yesShort := fs.Bool("y", false, "skip confirmation prompt")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		fmt.Fprintln(stdout, "No recorded commands to clear for this repository.")
		return nil
	}

	count, err := store.CountCommands(ctx, repo.ID)
	if err != nil {
		return err
	}
	if count == 0 {
		fmt.Fprintf(stdout, "No recorded commands to clear in %s.\n", repo.DisplayName)
		return nil
	}

	if !*yes && !*yesShort {
		fmt.Fprintf(stdout, "Delete %d stored command(s) for repository %s (%s)? [y/N]: ", count, repo.DisplayName, repo.RootPath)
		reader := bufio.NewReader(stdin)
		line, _ := reader.ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			fmt.Fprintln(stdout, "Cancelled; no commands deleted.")
			return nil
		}
	}

	deleted, err := store.ClearRepositoryCommands(ctx, repo.ID)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Deleted %d command(s) from %s.\n", deleted, repo.DisplayName)
	return nil
}

func cmdMemoryExport(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	format := fs.String("format", "json", "export format: json or text")
	limit := fs.Int("limit", 1000, "maximum commands to export")
	outPath := fs.String("out", "", "write export to file path instead of stdout")
	preview := fs.Bool("preview", false, "show a brief preview without writing a file")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true, "format": true, "limit": true, "out": true})); err != nil {
		return err
	}

	fmtName := strings.ToLower(strings.TrimSpace(*format))
	if fmtName != "json" && fmtName != "text" {
		return fmt.Errorf("unsupported export format %q (expected json or text)", *format)
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		fmt.Fprintln(stdout, "No recorded commands to export for this repository.")
		return nil
	}

	cmds, err := store.RecentCommands(ctx, repo.ID, memory.ListOptions{Limit: *limit})
	if err != nil {
		return err
	}

	if *preview {
		fmt.Fprintf(stdout, "Export preview for %s (%s)\n", repo.DisplayName, repo.RootPath)
		fmt.Fprintf(stdout, "Format:   %s\n", fmtName)
		fmt.Fprintf(stdout, "Commands: %d\n", len(cmds))
		sample := cmds
		if len(sample) > 5 {
			sample = sample[:5]
		}
		if len(sample) > 0 {
			fmt.Fprintln(stdout, "Sample (newest first):")
			for _, c := range sample {
				fmt.Fprintf(stdout, "  [%d] (exit=%d) %s\n", c.ID, c.ExitCode, summarizeCommand(c.Command, 80))
			}
		}
		return nil
	}

	var payload []byte
	if fmtName == "json" {
		doc := struct {
			Repository memory.Repository `json:"repository"`
			ExportedAt time.Time         `json:"exported_at"`
			Commands   []memory.Command  `json:"commands"`
		}{
			Repository: *repo,
			ExportedAt: time.Now().UTC(),
			Commands:   cmds,
		}
		payload, err = json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal export JSON: %w", err)
		}
		payload = append(payload, '\n')
	} else {
		var b strings.Builder
		for _, c := range cmds {
			fmt.Fprintf(&b, "%s\t%d\t%s\t%s\n", c.Timestamp.UTC().Format(time.RFC3339), c.ExitCode, c.Branch, strings.ReplaceAll(c.Command, "\n", `\n`))
		}
		payload = []byte(b.String())
	}

	if target := strings.TrimSpace(*outPath); target != "" {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create export directory: %w", err)
		}
		if err := os.WriteFile(target, payload, 0o644); err != nil {
			return fmt.Errorf("write export file %q: %w", target, err)
		}
		fmt.Fprintf(stdout, "Exported %d command(s) from %s to %s\n", len(cmds), repo.DisplayName, target)
		return nil
	}

	_, err = stdout.Write(payload)
	return err
}

func cmdMemoryImport(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory import", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoPathFlag := fs.String("repo", "", "target repository path (defaults to current Git repo)")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: autogit memory import <file.json> [--repo <path>]")
	}

	targetDir := strings.TrimSpace(*repoPathFlag)
	if targetDir == "" {
		targetDir = workDir
	}
	identity, err := memory.DiscoverRepository(ctx, targetDir)
	if err != nil {
		return fmt.Errorf("%w (run inside a Git repository or specify --repo <path>)", err)
	}

	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("read import file %q: %w", fs.Arg(0), err)
	}
	var doc struct {
		Commands []memory.Command `json:"commands"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse import JSON %q: %w", fs.Arg(0), err)
	}

	memCfg := loadRepoMemoryConfig(identity.RootPath)
	dbPath, err := memory.ResolveDBPath(memCfg.cfg.Storage.Path)
	if err != nil {
		return err
	}
	store, err := memory.Open(dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	privacyOpts := memory.PrivacyOptions{
		RedactSecrets:    memCfg.cfg.Privacy.RedactSecrets,
		ExcludeSensitive: memCfg.cfg.Privacy.ExcludeSensitive,
		ExcludePatterns:  memCfg.cfg.Privacy.ExcludePatterns,
		MaxCommandLength: memCfg.cfg.Privacy.MaxCommandLength,
	}

	var imported, duplicates, excluded int
	for _, c := range doc.Commands {
		if strings.TrimSpace(c.Command) == "" {
			continue
		}
		source := c.Source
		if strings.TrimSpace(source) == "" {
			source = "import"
		}
		res, err := memory.Ingest(ctx, store, memory.IngestInput{
			Command:          c.Command,
			Cwd:              identity.RootPath,
			Branch:           c.Branch,
			ExitCode:         c.ExitCode,
			Timestamp:        c.Timestamp,
			SessionID:        c.SessionID,
			DurationMS:       c.DurationMS,
			Source:           source,
			MaxCommandLength: memCfg.cfg.Privacy.MaxCommandLength,
			Privacy:          privacyOpts,
		})
		if err != nil {
			if errors.Is(err, memory.ErrEmptyCommand) {
				continue
			}
			return err
		}
		switch {
		case res.Excluded:
			excluded++
		case res.Duplicate:
			duplicates++
		default:
			imported++
		}
	}

	fmt.Fprintf(stdout, "Imported %d command(s) into %s (duplicates skipped: %d, excluded: %d).\n", imported, identity.DisplayName, duplicates, excluded)
	return nil
}

func cmdMemoryRelocate(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory relocate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	candidatesOnly := fs.Bool("candidates", false, "list relocation candidates sharing the current repo's remote URL")
	repoID := fs.Int64("id", 0, "existing repository ID to relocate")
	toPath := fs.String("to", "", "new repository root path (defaults to current Git repo root)")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"id": true, "to": true})); err != nil {
		return err
	}

	if *repoID > 0 {
		targetDir := strings.TrimSpace(*toPath)
		if targetDir == "" {
			identity, err := memory.DiscoverRepository(ctx, workDir)
			if err != nil {
				return fmt.Errorf("%w (specify --to <new-path> or run inside the relocated Git repo)", err)
			}
			targetDir = identity.RootPath
		}
		store, err := openMemoryStore(targetDir)
		if err != nil {
			return err
		}
		defer store.Close()

		relocated, err := store.RelocateRepository(ctx, *repoID, targetDir)
		if err != nil {
			return err
		}
		cnt, _ := store.CountCommands(ctx, relocated.ID)
		fmt.Fprintf(stdout, "Relocated repository ID %d to %s (%d command(s) preserved).\n", relocated.ID, relocated.RootPath, cnt)
		return nil
	}

	_ = candidatesOnly
	identity, err := memory.DiscoverRepository(ctx, workDir)
	if err != nil {
		return fmt.Errorf("%w (run inside a Git repository to inspect relocation candidates)", err)
	}
	if strings.TrimSpace(identity.RemoteURL) == "" {
		fmt.Fprintln(stdout, "Current repository has no origin remote URL configured; cannot search relocation candidates.")
		return nil
	}

	store, err := openMemoryStore(identity.RootPath)
	if err != nil {
		return err
	}
	defer store.Close()

	candidates, err := store.FindRelocationCandidates(ctx, identity.RemoteURL)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		fmt.Fprintf(stdout, "No tracked repositories found matching remote %s.\n", identity.RemoteURL)
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tOLD PATH EXISTS\tROOT PATH")
	for _, c := range candidates {
		fmt.Fprintf(tw, "%d\t%s\t%v\t%s\n", c.Repository.ID, c.Repository.DisplayName, c.OldPathExists, c.Repository.RootPath)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "\nNote: shared remote clones are never auto-merged. To relocate explicitly, run: autogit memory relocate --id <id> --to <new-path>")
	return nil
}

func cmdMemoryWorkflows(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return cmdMemoryWorkflowsDiscover(ctx, workDir, nil, stdout)
	}
	action := args[0]
	rest := args[1:]

	switch action {
	case "discover":
		return cmdMemoryWorkflowsDiscover(ctx, workDir, rest, stdout)
	case "list":
		return cmdMemoryWorkflowsList(ctx, workDir, rest, stdout)
	case "show":
		return cmdMemoryWorkflowsShow(ctx, workDir, rest, stdout)
	case "create":
		return cmdMemoryWorkflowsCreate(ctx, workDir, rest, stdout)
	case "rename":
		return cmdMemoryWorkflowsRename(ctx, workDir, rest, stdout)
	case "delete":
		return cmdMemoryWorkflowsDelete(ctx, workDir, rest, stdout)
	case "export":
		return cmdMemoryWorkflowsExport(ctx, workDir, rest, stdout)
	case "help", "--help", "-h":
		fmt.Fprint(stdout, `RepoMemory Workflows (informational only; never auto-executed)

Usage:
  autogit memory workflows <action> [options]

Actions:
  discover          Detect recurring command sequences (--repo, --min, --limit, --include-failed)
  list              List saved named workflows (--repo)
  show <name>       Display commands in a named workflow (--repo)
  export <name>     Print a saved workflow as shell script or JSON (--format shell|json, --repo)
  create <name>     Save a named workflow (--ids <id1,id2,...>, --desc <text>, --repo)
  rename <old> <new>  Rename a saved workflow (--repo)
  delete <name>     Delete a saved workflow (--repo; keeps command history)
`)
		return nil
	default:
		if strings.HasPrefix(action, "-") {
			return cmdMemoryWorkflowsDiscover(ctx, workDir, args, stdout)
		}
		return fmt.Errorf("unknown workflows action %q (expected discover, list, show, export, create, rename, delete)", action)
	}
}

func cmdMemoryWorkflowsDiscover(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory workflows discover", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	minOcc := fs.Int("min", 2, "minimum sequence occurrences")
	limit := fs.Int("limit", 10, "maximum workflows to display")
	includeFailed := fs.Bool("include-failed", false, "include non-zero exit commands in sequences")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true, "min": true, "limit": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	discovered, err := store.DiscoverWorkflows(ctx, repo.ID, memory.DiscoverOptions{
		MinOccurrences: *minOcc,
		SuccessOnly:    !*includeFailed,
		Limit:          *limit,
	})
	if err != nil {
		return err
	}
	if len(discovered) == 0 {
		fmt.Fprintf(stdout, "No recurring workflows detected in %s yet.\n", repo.DisplayName)
		return nil
	}

	for i, wf := range discovered {
		fmt.Fprintf(stdout, "%d. %s (x%d, last %s)\n", i+1, wf.Category, wf.Occurrences, wf.LastSeen.Local().Format("2006-01-02 15:04"))
		for _, c := range wf.Commands {
			fmt.Fprintf(stdout, "   - %s\n", summarizeCommand(c, 90))
		}
	}
	return nil
}

func cmdMemoryWorkflowsList(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory workflows list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		fmt.Fprintln(stdout, "No saved workflows for this repository yet.")
		return nil
	}

	list, err := store.ListWorkflows(ctx, repo.ID)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintf(stdout, "No saved workflows in %s.\n", repo.DisplayName)
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTEPS\tDESCRIPTION")
	for _, wd := range list {
		desc := wd.Workflow.Description
		if desc == "" {
			desc = "-"
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\n", wd.Workflow.Name, len(wd.Commands), desc)
	}
	return tw.Flush()
}

func cmdMemoryWorkflowsShow(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory workflows show", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: autogit memory workflows show <name> [--repo <name-or-path>]")
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		return fmt.Errorf("%w: workflow %q", memory.ErrNotFound, fs.Arg(0))
	}

	wd, err := store.GetWorkflowByName(ctx, repo.ID, fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Workflow: %s (%s)\n", wd.Workflow.Name, repo.DisplayName)
	if wd.Workflow.Description != "" {
		fmt.Fprintf(stdout, "Description: %s\n", wd.Workflow.Description)
	}
	fmt.Fprintln(stdout, "Steps:")
	for i, c := range wd.Commands {
		fmt.Fprintf(stdout, "  %d. [%d] %s\n", i+1, c.ID, summarizeCommand(c.Command, 100))
	}
	return nil
}

func cmdMemoryWorkflowsCreate(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory workflows create", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	idsRaw := fs.String("ids", "", "comma-separated command IDs in execution order")
	desc := fs.String("desc", "", "optional workflow description")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true, "ids": true, "desc": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: autogit memory workflows create <name> --ids <id1,id2,...> [--desc <text>] [--repo <name-or-path>]")
	}

	var ids []int64
	for _, part := range strings.Split(*idsRaw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return fmt.Errorf("invalid command ID %q", part)
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return errors.New("--ids must contain at least one command ID")
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		return fmt.Errorf("%w: no recorded commands in current repository", memory.ErrNotFound)
	}

	wd, err := store.CreateWorkflow(ctx, repo.ID, fs.Arg(0), *desc, ids)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Created workflow %q with %d step(s) in %s.\n", wd.Workflow.Name, len(wd.Commands), repo.DisplayName)
	return nil
}

func cmdMemoryWorkflowsRename(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory workflows rename", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: autogit memory workflows rename <old-name> <new-name> [--repo <name-or-path>]")
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		return fmt.Errorf("%w: workflow %q", memory.ErrNotFound, fs.Arg(0))
	}

	wf, err := store.RenameWorkflow(ctx, repo.ID, fs.Arg(0), fs.Arg(1))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Renamed workflow %q to %q in %s.\n", fs.Arg(0), wf.Name, repo.DisplayName)
	return nil
}

func cmdMemoryWorkflowsDelete(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory workflows delete", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: autogit memory workflows delete <name> [--repo <name-or-path>]")
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()

	if repo == nil {
		return fmt.Errorf("%w: workflow %q", memory.ErrNotFound, fs.Arg(0))
	}

	if err := store.DeleteWorkflow(ctx, repo.ID, fs.Arg(0)); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Deleted workflow %q from %s.\n", fs.Arg(0), repo.DisplayName)
	return nil
}

func cmdMemoryWorkflowsExport(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory workflows export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoSel := fs.String("repo", "", "target repository name or path")
	format := fs.String("format", "shell", "export format: shell or json")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"repo": true, "format": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: autogit memory workflows export <name> [--format shell|json] [--repo <name-or-path>]")
	}

	fmtName := strings.ToLower(strings.TrimSpace(*format))
	if fmtName != "shell" && fmtName != "json" {
		return fmt.Errorf("unsupported workflow export format %q (expected shell or json)", *format)
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		return fmt.Errorf("%w: workflow %q", memory.ErrNotFound, fs.Arg(0))
	}

	wd, err := store.GetWorkflowByName(ctx, repo.ID, fs.Arg(0))
	if err != nil {
		return err
	}
	if fmtName == "json" {
		return writeJSON(stdout, wd)
	}

	fmt.Fprintf(stdout, "# Workflow: %s (%s)\n", wd.Workflow.Name, repo.DisplayName)
	if wd.Workflow.Description != "" {
		fmt.Fprintf(stdout, "# %s\n", wd.Workflow.Description)
	}
	for _, c := range wd.Commands {
		fmt.Fprintln(stdout, c.Command)
	}
	return nil
}

func cmdMemoryInstallShell(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory install-shell", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	shellName := fs.String("shell", shell.DefaultShell(), "target shell: powershell, bash, or zsh")
	profile := fs.String("profile", "", "shell profile path override")
	binary := fs.String("binary", "", "path to autogit executable")
	if err := fs.Parse(args); err != nil {
		return err
	}

	res, err := shell.InstallShell(*shellName, shell.InstallOptions{
		ProfilePath: *profile,
		BinaryPath:  *binary,
	})
	if err != nil {
		return err
	}

	label := shellDisplayName(*shellName)
	fmt.Fprintf(stdout, "Installed %s hook script: %s\n", label, res.ScriptPath)
	switch {
	case res.CreatedProfile:
		fmt.Fprintf(stdout, "Created %s profile with RepoMemory hook: %s\n", label, res.ProfilePath)
	case res.ProfileUpdated:
		fmt.Fprintf(stdout, "Updated %s profile with RepoMemory hook: %s\n", label, res.ProfilePath)
	default:
		fmt.Fprintf(stdout, "%s profile already up to date: %s\n", label, res.ProfilePath)
	}
	fmt.Fprintf(stdout, "Restart your shell or source: '%s'\n", res.ProfilePath)
	return nil
}

func cmdMemoryUninstallShell(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory uninstall-shell", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	shellName := fs.String("shell", shell.DefaultShell(), "target shell: powershell, bash, or zsh")
	profile := fs.String("profile", "", "shell profile path override")
	if err := fs.Parse(args); err != nil {
		return err
	}

	res, err := shell.UninstallShell(*shellName, shell.UninstallOptions{
		ProfilePath: *profile,
	})
	if err != nil {
		return err
	}

	label := shellDisplayName(*shellName)
	if res.ProfileUpdated {
		fmt.Fprintf(stdout, "Removed RepoMemory block from %s profile: %s\n", label, res.ProfilePath)
	} else {
		fmt.Fprintf(stdout, "No RepoMemory block found in %s profile: %s\n", label, res.ProfilePath)
	}
	if res.ScriptRemoved {
		fmt.Fprintf(stdout, "Removed %s hook script: %s\n", label, res.ScriptPath)
	} else {
		fmt.Fprintf(stdout, "%s hook script not present: %s\n", label, res.ScriptPath)
	}
	return nil
}

func shellDisplayName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "powershell", "pwsh", "ps":
		return "PowerShell"
	case "bash":
		return "Bash"
	case "zsh":
		return "Zsh"
	default:
		return name
	}
}

func cmdMemoryShellStatus(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory shell-status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	shellName := fs.String("shell", shell.DefaultShell(), "target shell: powershell, bash, or zsh")
	profile := fs.String("profile", "", "shell profile path override")
	allShells := fs.Bool("all", false, "show status for powershell, bash, and zsh")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *allShells {
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "SHELL\tINSTALLED\tSCRIPT\tPROFILE")
		for _, sh := range []string{"powershell", "bash", "zsh"} {
			st, err := shell.GetShellStatus(sh, shell.InstallOptions{})
			if err != nil {
				fmt.Fprintf(tw, "%s\terror\t-\t%v\n", sh, err)
				continue
			}
			fmt.Fprintf(tw, "%s\t%v\t%v\t%s\n", st.Shell, st.HookInstalled, st.ScriptExists, st.ProfilePath)
		}
		return tw.Flush()
	}

	st, err := shell.GetShellStatus(*shellName, shell.InstallOptions{
		ProfilePath: *profile,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Shell:          %s\n", st.Shell)
	fmt.Fprintf(stdout, "Profile path:   %s (exists=%v)\n", st.ProfilePath, st.ProfileExists)
	fmt.Fprintf(stdout, "Hook installed: %v\n", st.HookInstalled)
	fmt.Fprintf(stdout, "Script path:    %s (exists=%v)\n", st.ScriptPath, st.ScriptExists)
	if pausePath, err := memory.DefaultPauseFilePath(); err == nil {
		if ps, paused := memory.ReadPauseState(pausePath); paused {
			if !ps.Until.IsZero() {
				fmt.Fprintf(stdout, "Capture paused: true (until %s", ps.Until.Local().Format(time.RFC3339))
			} else {
				fmt.Fprint(stdout, "Capture paused: true (indefinite")
			}
			if ps.Reason != "" {
				fmt.Fprintf(stdout, ", reason=%q", ps.Reason)
			}
			fmt.Fprintln(stdout, ")")
		} else {
			fmt.Fprintln(stdout, "Capture paused: false")
		}
	}
	return nil
}

func cmdMemoryPause(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory pause", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	forDur := fs.String("for", "", "optional pause duration (e.g. 30m, 2h)")
	reason := fs.String("reason", "", "optional reason for pausing capture")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"for": true, "reason": true})); err != nil {
		return err
	}

	var dur time.Duration
	if strings.TrimSpace(*forDur) != "" {
		parsed, err := time.ParseDuration(strings.TrimSpace(*forDur))
		if err != nil || parsed <= 0 {
			return fmt.Errorf("invalid duration %q (use e.g. 30m, 2h)", *forDur)
		}
		dur = parsed
	}

	pausePath, err := memory.DefaultPauseFilePath()
	if err != nil {
		return err
	}
	if err := memory.WritePauseState(pausePath, dur, *reason); err != nil {
		return err
	}
	if dur > 0 {
		fmt.Fprintf(stdout, "RepoMemory capture paused for %s.\n", dur)
	} else {
		fmt.Fprintln(stdout, "RepoMemory capture paused indefinitely. Run 'autogit memory resume' to re-enable.")
	}
	return nil
}

func cmdMemoryResume(stdout io.Writer) error {
	pausePath, err := memory.DefaultPauseFilePath()
	if err != nil {
		return err
	}
	if err := memory.ClearPauseState(pausePath); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "RepoMemory capture resumed.")
	return nil
}

func cmdMemoryPrune(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory prune", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	days := fs.Int("days", 0, "delete commands older than this many days")
	repoSel := fs.String("repo", "", "optional repository name or path (defaults to current repo)")
	allRepos := fs.Bool("all", false, "prune across all tracked repositories")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"days": true, "repo": true})); err != nil {
		return err
	}

	if *days < 1 {
		memCfg := loadRepoMemoryConfig(workDir)
		if memCfg.cfg.Retention.MaxAgeDays >= 1 {
			*days = memCfg.cfg.Retention.MaxAgeDays
		} else {
			return errors.New("specify --days <n> (>= 1) or configure memory.retention.max_age_days")
		}
	}

	if *allRepos {
		store, err := openMemoryStore(workDir)
		if err != nil {
			return err
		}
		defer store.Close()
		deleted, err := store.PruneOlderThan(ctx, *days, 0)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Pruned %d command(s) older than %d day(s) across all repositories.\n", deleted, *days)
		return nil
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		fmt.Fprintln(stdout, "No recorded commands to prune for this repository.")
		return nil
	}

	deleted, err := store.PruneOlderThan(ctx, *days, repo.ID)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Pruned %d command(s) older than %d day(s) from %s.\n", deleted, *days, repo.DisplayName)
	return nil
}

func cmdMemoryCheck(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	rebuildFTS := fs.Bool("rebuild-fts", false, "rebuild the optional FTS5 index from stored commands")
	repair := fs.Bool("repair", false, "back up a corrupt SQLite database and re-initialize a fresh one")
	if err := fs.Parse(args); err != nil {
		return err
	}

	memCfg := loadRepoMemoryConfig(workDir)
	dbPath, err := memory.ResolveDBPath(memCfg.cfg.Storage.Path)
	if err != nil {
		return err
	}

	store, openErr := memory.Open(dbPath)
	if openErr != nil {
		if !*repair {
			return openErr
		}
		backup, recErr := memory.RecoverCorruptDB(dbPath)
		if recErr != nil {
			return fmt.Errorf("open failed (%v) and repair failed: %w", openErr, recErr)
		}
		fmt.Fprintf(stdout, "Backed up corrupt DB to: %s\n", backup)
		store, err = memory.Open(dbPath)
		if err != nil {
			return err
		}
	}

	ok, detail, chkErr := store.CheckIntegrity(ctx)
	if (chkErr != nil || !ok) && *repair {
		_ = store.Close()
		backup, recErr := memory.RecoverCorruptDB(dbPath)
		if recErr != nil {
			return fmt.Errorf("integrity failed and repair failed: %w", recErr)
		}
		fmt.Fprintf(stdout, "Backed up corrupt DB to: %s\n", backup)
		store, err = memory.Open(dbPath)
		if err != nil {
			return err
		}
		ok, detail, chkErr = store.CheckIntegrity(ctx)
	}
	defer store.Close()
	if chkErr != nil {
		return chkErr
	}

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	if *rebuildFTS && store.FTS5Enabled() {
		if err := store.RebuildFTS(ctx); err != nil {
			return err
		}
	}

	paused := false
	if pausePath, err := memory.DefaultPauseFilePath(); err == nil {
		_, paused = memory.ReadPauseState(pausePath)
	}

	fmt.Fprintf(stdout, "Database path:   %s\n", store.Path())
	fmt.Fprintf(stdout, "Schema version:  %d\n", version)
	fmt.Fprintf(stdout, "FTS5 enabled:    %v\n", store.FTS5Enabled())
	fmt.Fprintf(stdout, "Integrity check: %s (ok=%v)\n", detail, ok)
	fmt.Fprintf(stdout, "Capture paused:  %v\n", paused)
	if *rebuildFTS && store.FTS5Enabled() {
		fmt.Fprintln(stdout, "FTS5 index:      rebuilt")
	}
	if !ok {
		return fmt.Errorf("SQLite integrity check failed: %s", detail)
	}
	return nil
}

func cmdMemoryInsights(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory insights", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 5, "maximum items per category")
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"n": true, "repo": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, map[string]any{})
		}
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	ins, err := store.RepositoryInsights(ctx, repo.ID, *limit)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, ins)
	}

	fmt.Fprintf(stdout, "Insights for %s (%s)\n", ins.Repository.DisplayName, ins.Repository.RootPath)
	fmt.Fprintln(stdout, "\nSlowest commands:")
	if len(ins.SlowestCommands) == 0 {
		fmt.Fprintln(stdout, "  (no duration measurements recorded yet)")
	} else {
		for _, s := range ins.SlowestCommands {
			fmt.Fprintf(stdout, "  avg=%dms max=%dms (x%d)  %s\n", s.AvgDurationMS, s.MaxDurationMS, s.Count, summarizeCommand(s.Command, 70))
		}
	}

	fmt.Fprintln(stdout, "\nFailure hotspots:")
	if len(ins.FailingCommands) == 0 {
		fmt.Fprintln(stdout, "  (no failed commands recorded)")
	} else {
		for _, f := range ins.FailingCommands {
			fmt.Fprintf(stdout, "  %d/%d failed (%.0f%%)  %s\n", f.Failures, f.Total, f.FailureRate*100, summarizeCommand(f.Command, 70))
		}
	}

	peakHour, peakCount := 0, 0
	for h, cnt := range ins.ActiveHours {
		if cnt > peakCount {
			peakHour, peakCount = h, cnt
		}
	}
	if peakCount > 0 {
		fmt.Fprintf(stdout, "\nPeak activity hour: %02d:00 (%d command(s))\n", peakHour, peakCount)
	}
	return nil
}

func cmdMemoryTrends(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory trends", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	days := fs.Int("days", 14, "number of past days to summarize")
	repoSel := fs.String("repo", "", "target repository name or path")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"days": true, "repo": true})); err != nil {
		return err
	}

	store, repo, err := openMemoryStoreAndRepo(ctx, workDir, *repoSel)
	if err != nil {
		return err
	}
	defer store.Close()
	if repo == nil {
		if *asJSON {
			return writeJSON(stdout, []memory.DailyTrend{})
		}
		fmt.Fprintln(stdout, "No recorded commands for this repository yet.")
		return nil
	}

	trends, err := store.RepositoryTrends(ctx, repo.ID, *days)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, trends)
	}
	if len(trends) == 0 {
		fmt.Fprintf(stdout, "No commands recorded in %s over the past %d day(s).\n", repo.DisplayName, *days)
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "DATE\tTOTAL\tOK\tFAIL\tUNIQUE")
	for _, tr := range trends {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\n", tr.Date, tr.TotalCommands, tr.SuccessCount, tr.FailureCount, tr.UniqueCommands)
	}
	return tw.Flush()
}

func cmdMemoryCompact(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory compact", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	store, err := openMemoryStore(workDir)
	if err != nil {
		return err
	}
	defer store.Close()

	res, err := store.Compact(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "Compacted %s: %d -> %d bytes\n", store.Path(), res.BeforeBytes, res.AfterBytes)
	return nil
}

func cmdMemoryOverview(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory overview", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("n", 5, "maximum top repositories to list")
	asJSON := fs.Bool("json", false, "output overview as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	store, err := openMemoryStore(workDir)
	if err != nil {
		return err
	}
	defer store.Close()

	ov, err := store.Overview(ctx, *limit)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, ov)
	}

	fmt.Fprintf(stdout, "Database path:   %s (%d bytes)\n", ov.DBPath, ov.DBSizeBytes)
	fmt.Fprintf(stdout, "Tracked repos:   %d\n", ov.TotalRepos)
	fmt.Fprintf(stdout, "Total commands:  %d (ok=%d, fail=%d)\n", ov.TotalCommands, ov.SuccessCount, ov.FailureCount)
	if len(ov.TopRepos) > 0 {
		fmt.Fprintln(stdout, "\nMost active repositories:")
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tCOMMANDS\tROOT PATH")
		for _, r := range ov.TopRepos {
			fmt.Fprintf(tw, "%s\t%d\t%s\n", r.Repository.DisplayName, r.CommandCount, r.Repository.RootPath)
		}
		return tw.Flush()
	}
	return nil
}

func cmdMemoryPrivacyTest(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory privacy-test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(reorderFlags(args, nil)); err != nil {
		return err
	}
	sample := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if sample == "" {
		return errors.New("usage: autogit memory privacy-test <command> [--json]")
	}

	cfgRoot := workDir
	if repo, err := memory.DiscoverRepository(ctx, workDir); err == nil {
		cfgRoot = repo.RootPath
	}
	memCfg := loadRepoMemoryConfig(cfgRoot)
	res := memory.SanitizeCommand(sample, memory.PrivacyOptions{
		RedactSecrets:    memCfg.cfg.Privacy.RedactSecrets,
		ExcludeSensitive: memCfg.cfg.Privacy.ExcludeSensitive,
		ExcludePatterns:  memCfg.cfg.Privacy.ExcludePatterns,
		MaxCommandLength: memCfg.cfg.Privacy.MaxCommandLength,
	})
	if *asJSON {
		return writeJSON(stdout, res)
	}

	fmt.Fprintf(stdout, "Excluded:  %v\n", res.Excluded)
	fmt.Fprintf(stdout, "Redacted:  %v\n", res.Redacted)
	fmt.Fprintf(stdout, "Truncated: %v\n", res.Truncated)
	if res.Reason != "" {
		fmt.Fprintf(stdout, "Reason:    %s\n", res.Reason)
	}
	if !res.Excluded {
		fmt.Fprintf(stdout, "Stored as: %s\n", res.Command)
	}
	return nil
}

func cmdMemoryGC(ctx context.Context, workDir string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory gc", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dryRun := fs.Bool("dry-run", false, "preview orphan repositories without deleting")
	yes := fs.Bool("yes", false, "skip confirmation prompt")
	yesShort := fs.Bool("y", false, "skip confirmation prompt")
	asJSON := fs.Bool("json", false, "output result as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	store, err := openMemoryStore(workDir)
	if err != nil {
		return err
	}
	defer store.Close()

	orphans, err := store.FindOrphanRepositories(ctx)
	if err != nil {
		return err
	}
	if len(orphans) == 0 {
		if *asJSON {
			return writeJSON(stdout, []memory.OrphanRepo{})
		}
		fmt.Fprintln(stdout, "No orphan repositories found; all tracked paths exist on disk.")
		return nil
	}

	if *dryRun || *asJSON {
		if *asJSON && *dryRun {
			return writeJSON(stdout, orphans)
		}
		if *dryRun {
			fmt.Fprintf(stdout, "Found %d orphan repository record(s) (dry-run):\n", len(orphans))
			for _, o := range orphans {
				fmt.Fprintf(stdout, "  [%d] %s (%d command(s)) -> %s\n", o.Repository.ID, o.Repository.DisplayName, o.CommandCount, o.Repository.RootPath)
			}
			return nil
		}
	}

	if !*yes && !*yesShort {
		fmt.Fprintf(stdout, "Delete %d orphan repository record(s) whose directories no longer exist? [y/N]: ", len(orphans))
		reader := bufio.NewReader(stdin)
		line, _ := reader.ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			fmt.Fprintln(stdout, "Cancelled; no orphan repositories deleted.")
			return nil
		}
	}

	var removed int
	for _, o := range orphans {
		if _, err := store.DeleteRepositoryByID(ctx, o.Repository.ID); err != nil {
			return err
		}
		removed++
	}
	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"removed_repos": removed,
			"orphans":       orphans,
		})
	}
	fmt.Fprintf(stdout, "Removed %d orphan repository record(s).\n", removed)
	return nil
}

func parseSinceArg(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, nil
	}
	if strings.HasSuffix(trimmed, "d") && len(trimmed) > 1 {
		daysStr := strings.TrimSuffix(trimmed, "d")
		if days, err := strconv.Atoi(daysStr); err == nil && days > 0 {
			return time.Now().UTC().AddDate(0, 0, -days), nil
		}
	}
	if d, err := time.ParseDuration(trimmed); err == nil && d > 0 {
		return time.Now().UTC().Add(-d), nil
	}
	if t, err := time.Parse("2006-01-02", trimmed); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("invalid --since value %q (use e.g. 24h, 7d, or YYYY-MM-DD)", raw)
}

func cmdMemoryCapture(ctx context.Context, workDir string, args []string) error {
	if os.Getenv("AUTOGIT_MEMORY_DISABLED") == "1" {
		return nil
	}
	if pausePath, err := memory.DefaultPauseFilePath(); err == nil {
		if _, paused := memory.ReadPauseState(pausePath); paused {
			return nil
		}
	}

	fs := flag.NewFlagSet("memory capture", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cwd := fs.String("cwd", "", "working directory where command executed")
	cmdText := fs.String("command", "", "command text")
	cmdB64 := fs.String("command-b64", "", "base64-encoded UTF-8 command text")
	exitCode := fs.Int("exit-code", 0, "command exit code")
	sessionID := fs.String("session-id", "", "terminal session ID")
	shellName := fs.String("shell", "", "shell name (e.g. powershell, pwsh)")
	durationMS := fs.Int64("duration-ms", 0, "command duration in milliseconds")
	source := fs.String("source", "powershell-hook", "capture source identifier")
	if err := fs.Parse(args); err != nil {
		return err
	}

	command := *cmdText
	if *cmdB64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(*cmdB64)
		if err != nil {
			return fmt.Errorf("decode command-b64: %w", err)
		}
		command = string(decoded)
	}
	if strings.TrimSpace(command) == "" {
		return nil
	}

	targetDir := strings.TrimSpace(*cwd)
	if targetDir == "" {
		targetDir = workDir
	}

	repo, err := memory.DiscoverRepository(ctx, targetDir)
	if err != nil {
		if errors.Is(err, memory.ErrNotInGitRepo) {
			return nil
		}
		return err
	}

	memCfg := loadRepoMemoryConfig(repo.RootPath)
	if memCfg.explicit {
		if !memCfg.cfg.Enabled {
			return nil
		}
		sh := strings.ToLower(strings.TrimSpace(*shellName))
		if (sh == "powershell" || sh == "pwsh") && !memCfg.cfg.Capture.PowerShell {
			return nil
		}
	}

	dbPath, err := memory.ResolveDBPath(memCfg.cfg.Storage.Path)
	if err != nil {
		return err
	}

	store, err := memory.Open(dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	res, err := memory.Ingest(ctx, store, memory.IngestInput{
		Command:          command,
		Cwd:              targetDir,
		Branch:           repo.Branch,
		ExitCode:         *exitCode,
		Timestamp:        time.Now().UTC(),
		SessionID:        *sessionID,
		Shell:            *shellName,
		DurationMS:       *durationMS,
		Source:           *source,
		MaxCommandLength: memCfg.cfg.Privacy.MaxCommandLength,
		Privacy: memory.PrivacyOptions{
			RedactSecrets:    memCfg.cfg.Privacy.RedactSecrets,
			ExcludeSensitive: memCfg.cfg.Privacy.ExcludeSensitive,
			ExcludePatterns:  memCfg.cfg.Privacy.ExcludePatterns,
			MaxCommandLength: memCfg.cfg.Privacy.MaxCommandLength,
		},
	})
	if errors.Is(err, memory.ErrNotInGitRepo) || errors.Is(err, memory.ErrEmptyCommand) {
		return nil
	}
	if err != nil {
		return err
	}
	if res != nil && res.Repository != nil && memCfg.cfg.Retention.Enabled && memCfg.cfg.Retention.MaxAgeDays >= 1 {
		_, _ = store.PruneOlderThan(ctx, memCfg.cfg.Retention.MaxAgeDays, res.Repository.ID)
	}
	return nil
}

func openMemoryStore(workDir string) (*memory.SQLiteStore, error) {
	memCfg := loadRepoMemoryConfig(workDir)
	dbPath, err := memory.ResolveDBPath(memCfg.cfg.Storage.Path)
	if err != nil {
		return nil, err
	}
	return memory.Open(dbPath)
}

func openMemoryStoreAndRepo(ctx context.Context, workDir, repoSelector string) (*memory.SQLiteStore, *memory.Repository, error) {
	sel := strings.TrimSpace(repoSelector)
	if sel != "" {
		store, err := openMemoryStore(workDir)
		if err != nil {
			return nil, nil, err
		}
		repo, err := store.ResolveRepository(ctx, sel)
		if err != nil {
			_ = store.Close()
			return nil, nil, err
		}
		return store, repo, nil
	}

	// Default context is strictly the current Git repository; never fall back to global history.
	identity, err := memory.DiscoverRepository(ctx, workDir)
	if err != nil {
		return nil, nil, fmt.Errorf("%w (run inside a Git repository or specify --repo <name-or-path>)", err)
	}

	memCfg := loadRepoMemoryConfig(identity.RootPath)
	dbPath, err := memory.ResolveDBPath(memCfg.cfg.Storage.Path)
	if err != nil {
		return nil, nil, err
	}
	store, err := memory.Open(dbPath)
	if err != nil {
		return nil, nil, err
	}

	repo, err := store.GetRepositoryByCanonicalPath(ctx, identity.CanonicalPath)
	if err != nil {
		if errors.Is(err, memory.ErrNotFound) {
			return store, nil, nil
		}
		_ = store.Close()
		return nil, nil, err
	}
	return store, repo, nil
}

func writeCommandTable(w io.Writer, cmds []memory.Command) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tTIME\tBRANCH\tEXIT\tCOMMAND")
	for _, c := range cmds {
		ts := "-"
		if !c.Timestamp.IsZero() {
			ts = c.Timestamp.Local().Format("2006-01-02 15:04")
		}
		branch := c.Branch
		if branch == "" {
			branch = "-"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%s\n", c.ID, ts, branch, c.ExitCode, summarizeCommand(c.Command, 80))
	}
	return tw.Flush()
}

func summarizeCommand(cmd string, maxLen int) string {
	single := strings.ReplaceAll(cmd, "\r\n", " ↵ ")
	single = strings.ReplaceAll(single, "\n", " ↵ ")
	single = strings.TrimSpace(single)
	runes := []rune(single)
	if maxLen > 3 && len(runes) > maxLen {
		return string(runes[:maxLen-3]) + "..."
	}
	return single
}

func resolveLimit(shortVal, longVal int, fs *flag.FlagSet) int {
	val := shortVal
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "limit" {
			val = longVal
		}
		if f.Name == "n" {
			val = shortVal
		}
	})
	return val
}

// reorderFlags moves flags (and their values when listed in valueFlags) ahead of
// positional arguments so users can run e.g. `autogit memory search docker --repo autogit`.
func reorderFlags(args []string, valueFlags map[string]bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			name := strings.TrimLeft(arg, "-")
			if !strings.Contains(name, "=") && valueFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, arg)
	}
	return append(flags, positional...)
}

type repoMemorySettings struct {
	explicit bool
	cfg      config.MemoryConfig
}

func loadRepoMemoryConfig(repoRoot string) repoMemorySettings {
	defaults := config.Default().Memory
	cfgPath := filepath.Join(repoRoot, config.DefaultFileName)
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return repoMemorySettings{explicit: false, cfg: defaults}
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return repoMemorySettings{explicit: false, cfg: defaults}
	}
	memRaw, ok := raw["memory"]
	if !ok {
		return repoMemorySettings{explicit: false, cfg: defaults}
	}

	cfg := defaults
	if err := json.Unmarshal(memRaw, &cfg); err != nil {
		return repoMemorySettings{explicit: false, cfg: defaults}
	}
	return repoMemorySettings{explicit: true, cfg: cfg}
}
