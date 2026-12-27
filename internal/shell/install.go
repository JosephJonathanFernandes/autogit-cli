package shell

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// InstallOptions configures PowerShell hook installation and status inspection.
type InstallOptions struct {
	ProfilePath string
	ScriptPath  string
	BinaryPath  string
}

// InstallResult summarizes changes performed by InstallPowerShell.
type InstallResult struct {
	ProfilePath    string
	ScriptPath     string
	ProfileUpdated bool
	CreatedProfile bool
}

// UninstallOptions configures safe removal of the PowerShell hook.
type UninstallOptions struct {
	ProfilePath string
	ScriptPath  string
}

// UninstallResult summarizes changes performed by UninstallPowerShell.
type UninstallResult struct {
	ProfilePath    string
	ScriptPath     string
	ProfileUpdated bool
	ScriptRemoved  bool
}

// ShellStatus reports current installation state without modifying any files.
type ShellStatus struct {
	Shell         string
	ProfilePath   string
	ScriptPath    string
	ProfileExists bool
	HookInstalled bool
	ScriptExists  bool
}

// InstallPowerShell writes the embedded PowerShell hook script and idempotently
// installs a managed block into the user's PowerShell profile without overwriting
// any existing profile content.
func InstallPowerShell(opts InstallOptions) (*InstallResult, error) {
	profilePath, scriptPath, err := resolvePaths(opts.ProfilePath, opts.ScriptPath)
	if err != nil {
		return nil, err
	}

	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		if exe, exeErr := os.Executable(); exeErr == nil {
			binaryPath = filepath.Clean(exe)
		} else {
			binaryPath = "autogit"
		}
	}

	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		return nil, fmt.Errorf("create shell script directory: %w", err)
	}
	renderedScript := RenderPowerShellScript(binaryPath)
	if err := os.WriteFile(scriptPath, []byte(renderedScript), 0o644); err != nil {
		return nil, fmt.Errorf("write PowerShell hook script %q: %w", scriptPath, err)
	}

	createdProfile := false
	existing := ""
	data, err := os.ReadFile(profilePath)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read PowerShell profile %q: %w", profilePath, err)
		}
		createdProfile = true
	} else {
		existing = string(data)
	}

	block := RenderProfileBlock(scriptPath)
	updated, changed := UpsertManagedBlock(existing, block)
	if changed {
		if err := os.MkdirAll(filepath.Dir(profilePath), 0o755); err != nil {
			return nil, fmt.Errorf("create PowerShell profile directory: %w", err)
		}
		if err := os.WriteFile(profilePath, []byte(updated), 0o644); err != nil {
			return nil, fmt.Errorf("write PowerShell profile %q: %w", profilePath, err)
		}
	}

	return &InstallResult{
		ProfilePath:    profilePath,
		ScriptPath:     scriptPath,
		ProfileUpdated: changed,
		CreatedProfile: createdProfile && changed,
	}, nil
}

// UninstallPowerShell removes only the managed block from the PowerShell profile
// (preserving all user content) and deletes the installed hook script if present.
func UninstallPowerShell(opts UninstallOptions) (*UninstallResult, error) {
	profilePath, scriptPath, err := resolvePaths(opts.ProfilePath, opts.ScriptPath)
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
			return nil, fmt.Errorf("read PowerShell profile %q: %w", profilePath, err)
		}
	} else {
		updated, removed := RemoveManagedBlock(string(data))
		if removed {
			if err := os.WriteFile(profilePath, []byte(updated), 0o644); err != nil {
				return nil, fmt.Errorf("update PowerShell profile %q: %w", profilePath, err)
			}
			res.ProfileUpdated = true
		}
	}

	if err := os.Remove(scriptPath); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("remove PowerShell hook script %q: %w", scriptPath, err)
		}
	} else {
		res.ScriptRemoved = true
	}

	return res, nil
}

// PowerShellStatus inspects the PowerShell profile and hook script without making changes.
func PowerShellStatus(opts InstallOptions) (*ShellStatus, error) {
	profilePath, scriptPath, err := resolvePaths(opts.ProfilePath, opts.ScriptPath)
	if err != nil {
		return nil, err
	}

	status := &ShellStatus{
		Shell:       "powershell",
		ProfilePath: profilePath,
		ScriptPath:  scriptPath,
	}

	data, err := os.ReadFile(profilePath)
	if err == nil {
		status.ProfileExists = true
		status.HookInstalled = HasManagedBlock(string(data))
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read PowerShell profile %q: %w", profilePath, err)
	}

	if _, err := os.Stat(scriptPath); err == nil {
		status.ScriptExists = true
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("stat PowerShell hook script %q: %w", scriptPath, err)
	}

	return status, nil
}

func resolvePaths(profilePath, scriptPath string) (string, string, error) {
	resolvedProfile := strings.TrimSpace(profilePath)
	if resolvedProfile == "" {
		p, err := DefaultPowerShellProfilePath()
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
		s, err := DefaultScriptPath()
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
