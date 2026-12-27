package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"autogit/internal/config"
	"autogit/internal/memory"
	"autogit/internal/shell"
)

func cmdMemory(ctx context.Context, workDir string, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		printMemoryUsage(stdout)
		return nil
	}

	sub := args[0]
	subArgs := args[1:]

	switch sub {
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
		return fmt.Errorf("unknown memory subcommand %q (expected install-shell, uninstall-shell, shell-status, capture)", sub)
	}
}

func printMemoryUsage(w io.Writer) {
	fmt.Fprintf(w, `RepoMemory (optional local command history)

Usage:
  autogit memory <subcommand> [options]

Subcommands:
  install-shell     Install the PowerShell capture hook (--profile <path>, --binary <path>)
  uninstall-shell   Safely remove the PowerShell capture hook (--profile <path>)
  shell-status      Show PowerShell hook installation status (--profile <path>)
  capture           Internal command used by shell hooks to ingest a completed command
  help              Show this help message
`)
}

func cmdMemoryInstallShell(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory install-shell", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	profile := fs.String("profile", "", "PowerShell profile path override")
	binary := fs.String("binary", "", "path to autogit executable")
	if err := fs.Parse(args); err != nil {
		return err
	}

	res, err := shell.InstallPowerShell(shell.InstallOptions{
		ProfilePath: *profile,
		BinaryPath:  *binary,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Installed PowerShell hook script: %s\n", res.ScriptPath)
	switch {
	case res.CreatedProfile:
		fmt.Fprintf(stdout, "Created PowerShell profile with RepoMemory hook: %s\n", res.ProfilePath)
	case res.ProfileUpdated:
		fmt.Fprintf(stdout, "Updated PowerShell profile with RepoMemory hook: %s\n", res.ProfilePath)
	default:
		fmt.Fprintf(stdout, "PowerShell profile already up to date: %s\n", res.ProfilePath)
	}
	fmt.Fprintf(stdout, "Restart PowerShell or run: . '%s'\n", res.ProfilePath)
	return nil
}

func cmdMemoryUninstallShell(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory uninstall-shell", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	profile := fs.String("profile", "", "PowerShell profile path override")
	if err := fs.Parse(args); err != nil {
		return err
	}

	res, err := shell.UninstallPowerShell(shell.UninstallOptions{
		ProfilePath: *profile,
	})
	if err != nil {
		return err
	}

	if res.ProfileUpdated {
		fmt.Fprintf(stdout, "Removed RepoMemory block from PowerShell profile: %s\n", res.ProfilePath)
	} else {
		fmt.Fprintf(stdout, "No RepoMemory block found in PowerShell profile: %s\n", res.ProfilePath)
	}
	if res.ScriptRemoved {
		fmt.Fprintf(stdout, "Removed PowerShell hook script: %s\n", res.ScriptPath)
	} else {
		fmt.Fprintf(stdout, "PowerShell hook script not present: %s\n", res.ScriptPath)
	}
	return nil
}

func cmdMemoryShellStatus(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("memory shell-status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	profile := fs.String("profile", "", "PowerShell profile path override")
	if err := fs.Parse(args); err != nil {
		return err
	}

	st, err := shell.PowerShellStatus(shell.InstallOptions{
		ProfilePath: *profile,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Shell:          %s\n", st.Shell)
	fmt.Fprintf(stdout, "Profile path:   %s (exists=%v)\n", st.ProfilePath, st.ProfileExists)
	fmt.Fprintf(stdout, "Hook installed: %v\n", st.HookInstalled)
	fmt.Fprintf(stdout, "Script path:    %s (exists=%v)\n", st.ScriptPath, st.ScriptExists)
	return nil
}

func cmdMemoryCapture(ctx context.Context, workDir string, args []string) error {
	if os.Getenv("AUTOGIT_MEMORY_DISABLED") == "1" {
		return nil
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

	_, err = memory.Ingest(ctx, store, memory.IngestInput{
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
	})
	if errors.Is(err, memory.ErrNotInGitRepo) || errors.Is(err, memory.ErrEmptyCommand) {
		return nil
	}
	return err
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
