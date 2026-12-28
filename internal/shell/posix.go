package shell

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed scripts/autogit.bash
var bashScriptTemplate string

//go:embed scripts/autogit.zsh
var zshScriptTemplate string

// DefaultShell returns the platform default shell name for RepoMemory hooks.
func DefaultShell() string {
	if runtime.GOOS == "windows" {
		return "powershell"
	}
	return "bash"
}

// RenderBashScript returns the embedded Bash hook configured with binaryPath.
func RenderBashScript(binaryPath string) string {
	bin := strings.TrimSpace(binaryPath)
	if bin == "" {
		bin = "autogit"
	}
	return strings.ReplaceAll(bashScriptTemplate, "__AUTOGIT_BINARY__", escapePOSIXSingleQuoted(bin))
}

// RenderZshScript returns the embedded Zsh hook configured with binaryPath.
func RenderZshScript(binaryPath string) string {
	bin := strings.TrimSpace(binaryPath)
	if bin == "" {
		bin = "autogit"
	}
	return strings.ReplaceAll(zshScriptTemplate, "__AUTOGIT_BINARY__", escapePOSIXSingleQuoted(bin))
}

// DefaultPosixScriptPath returns $AUTOGIT_HOME/shell/autogit.<shell> (or under ~/.autogit/shell).
func DefaultPosixScriptPath(shellName string) (string, error) {
	ext := strings.ToLower(strings.TrimSpace(shellName))
	if ext != "bash" && ext != "zsh" {
		return "", fmt.Errorf("unsupported POSIX shell %q", shellName)
	}
	fileName := "autogit." + ext
	if home := strings.TrimSpace(os.Getenv("AUTOGIT_HOME")); home != "" {
		return filepath.Clean(filepath.Join(home, "shell", fileName)), nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	return filepath.Clean(filepath.Join(userHome, ".autogit", "shell", fileName)), nil
}

// DefaultBashProfilePath returns ~/.bashrc.
func DefaultBashProfilePath() (string, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	return filepath.Clean(filepath.Join(userHome, ".bashrc")), nil
}

// DefaultZshProfilePath returns ~/.zshrc.
func DefaultZshProfilePath() (string, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	return filepath.Clean(filepath.Join(userHome, ".zshrc")), nil
}

// RenderPosixProfileBlock builds the idempotent managed block that sources scriptPath
// only when present.
func RenderPosixProfileBlock(scriptPath string) string {
	escaped := escapePOSIXSingleQuoted(filepath.ToSlash(filepath.Clean(scriptPath)))
	return strings.Join([]string{
		BlockStartMarker,
		fmt.Sprintf("[ -f '%s' ] && . '%s'", escaped, escaped),
		BlockEndMarker,
	}, "\n")
}

// InstallShell installs the requested shell hook ("powershell", "bash", or "zsh")
// idempotently without overwriting existing user profile lines.
func InstallShell(shellName string, opts InstallOptions) (*InstallResult, error) {
	sh := normalizeShellName(shellName)
	if sh == "powershell" {
		return InstallPowerShell(opts)
	}
	if sh != "bash" && sh != "zsh" {
		return nil, fmt.Errorf("unsupported shell %q (expected powershell, bash, or zsh)", shellName)
	}

	profilePath, scriptPath, err := resolvePosixPaths(sh, opts.ProfilePath, opts.ScriptPath)
	if err != nil {
		return nil, err
	}

	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		if exe, exeErr := os.Executable(); exeErr == nil {
			binaryPath = filepath.ToSlash(filepath.Clean(exe))
		} else {
			binaryPath = "autogit"
		}
	}

	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		return nil, fmt.Errorf("create shell script directory: %w", err)
	}
	var rendered string
	if sh == "bash" {
		rendered = RenderBashScript(binaryPath)
	} else {
		rendered = RenderZshScript(binaryPath)
	}
	if err := os.WriteFile(scriptPath, []byte(rendered), 0o644); err != nil {
		return nil, fmt.Errorf("write %s hook script %q: %w", sh, scriptPath, err)
	}

	createdProfile := false
	existing := ""
	data, err := os.ReadFile(profilePath)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read %s profile %q: %w", sh, profilePath, err)
		}
		createdProfile = true
	} else {
		existing = string(data)
	}

	updated, changed := UpsertManagedBlock(existing, RenderPosixProfileBlock(scriptPath))
	if changed {
		if err := os.MkdirAll(filepath.Dir(profilePath), 0o755); err != nil {
			return nil, fmt.Errorf("create %s profile directory: %w", sh, err)
		}
		if err := os.WriteFile(profilePath, []byte(updated), 0o644); err != nil {
			return nil, fmt.Errorf("write %s profile %q: %w", sh, profilePath, err)
		}
	}

	return &InstallResult{
		ProfilePath:    profilePath,
		ScriptPath:     scriptPath,
		ProfileUpdated: changed,
		CreatedProfile: createdProfile && changed,
	}, nil
}

// UninstallShell removes the managed hook block and script for "powershell", "bash", or "zsh".
func UninstallShell(shellName string, opts UninstallOptions) (*UninstallResult, error) {
	sh := normalizeShellName(shellName)
	if sh == "powershell" {
		return UninstallPowerShell(opts)
	}
	if sh != "bash" && sh != "zsh" {
		return nil, fmt.Errorf("unsupported shell %q (expected powershell, bash, or zsh)", shellName)
	}

	profilePath, scriptPath, err := resolvePosixPaths(sh, opts.ProfilePath, opts.ScriptPath)
	if err != nil {
		return nil, err
	}

	res := &UninstallResult{
		ProfilePath: profilePath,
		ScriptPath:  scriptPath,
	}

	data, err := os.ReadFile(profilePath)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read %s profile %q: %w", sh, profilePath, err)
		}
	} else {
		updated, removed := RemoveManagedBlock(string(data))
		if removed {
			if err := os.WriteFile(profilePath, []byte(updated), 0o644); err != nil {
				return nil, fmt.Errorf("update %s profile %q: %w", sh, profilePath, err)
			}
			res.ProfileUpdated = true
		}
	}

	if err := os.Remove(scriptPath); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("remove %s hook script %q: %w", sh, scriptPath, err)
		}
	} else {
		res.ScriptRemoved = true
	}

	return res, nil
}

// GetShellStatus inspects installation state for "powershell", "bash", or "zsh" without modifying files.
func GetShellStatus(shellName string, opts InstallOptions) (*ShellStatus, error) {
	sh := normalizeShellName(shellName)
	if sh == "powershell" {
		return PowerShellStatus(opts)
	}
	if sh != "bash" && sh != "zsh" {
		return nil, fmt.Errorf("unsupported shell %q (expected powershell, bash, or zsh)", shellName)
	}

	profilePath, scriptPath, err := resolvePosixPaths(sh, opts.ProfilePath, opts.ScriptPath)
	if err != nil {
		return nil, err
	}

	st := &ShellStatus{
		Shell:       sh,
		ProfilePath: profilePath,
		ScriptPath:  scriptPath,
	}

	data, err := os.ReadFile(profilePath)
	if err == nil {
		st.ProfileExists = true
		st.HookInstalled = HasManagedBlock(string(data))
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s profile %q: %w", sh, profilePath, err)
	}

	if _, err := os.Stat(scriptPath); err == nil {
		st.ScriptExists = true
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("stat %s hook script %q: %w", sh, scriptPath, err)
	}

	return st, nil
}

func normalizeShellName(raw string) string {
	sh := strings.ToLower(strings.TrimSpace(raw))
	if sh == "" {
		return DefaultShell()
	}
	if sh == "pwsh" || sh == "ps" {
		return "powershell"
	}
	return sh
}

func resolvePosixPaths(shellName, profilePath, scriptPath string) (string, string, error) {
	resolvedProfile := strings.TrimSpace(profilePath)
	if resolvedProfile == "" {
		var (
			p   string
			err error
		)
		if shellName == "bash" {
			p, err = DefaultBashProfilePath()
		} else {
			p, err = DefaultZshProfilePath()
		}
		if err != nil {
			return "", "", err
		}
		resolvedProfile = p
	} else {
		abs, err := filepath.Abs(resolvedProfile)
		if err != nil {
			return "", "", fmt.Errorf("resolve profile path %q: %w", resolvedProfile, err)
		}
		resolvedProfile = filepath.Clean(abs)
	}

	resolvedScript := strings.TrimSpace(scriptPath)
	if resolvedScript == "" {
		s, err := DefaultPosixScriptPath(shellName)
		if err != nil {
			return "", "", err
		}
		resolvedScript = s
	} else {
		abs, err := filepath.Abs(resolvedScript)
		if err != nil {
			return "", "", fmt.Errorf("resolve script path %q: %w", resolvedScript, err)
		}
		resolvedScript = filepath.Clean(abs)
	}

	return resolvedProfile, resolvedScript, nil
}

func escapePOSIXSingleQuoted(s string) string {
	return strings.ReplaceAll(s, `'`, `'\''`)
}
