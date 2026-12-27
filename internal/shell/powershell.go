package shell

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// BlockStartMarker delimits the beginning of AutoGit's managed PowerShell profile block.
	BlockStartMarker = "# >>> AutoGit RepoMemory >>>"
	// BlockEndMarker delimits the end of AutoGit's managed PowerShell profile block.
	BlockEndMarker = "# <<< AutoGit RepoMemory <<<"

	// ScriptFileName is the filename of the installed PowerShell hook script.
	ScriptFileName = "autogit.ps1"
)

//go:embed scripts/autogit.ps1
var powerShellScriptTemplate string

// DefaultScriptPath returns $AUTOGIT_HOME/shell/autogit.ps1 when AUTOGIT_HOME is set,
// otherwise ~/.autogit/shell/autogit.ps1.
func DefaultScriptPath() (string, error) {
	if home := strings.TrimSpace(os.Getenv("AUTOGIT_HOME")); home != "" {
		return filepath.Clean(filepath.Join(home, "shell", ScriptFileName)), nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	return filepath.Clean(filepath.Join(userHome, ".autogit", "shell", ScriptFileName)), nil
}

// DefaultPowerShellProfilePath returns the current user's PowerShell profile path.
// It honors AUTOGIT_PS_PROFILE when set (useful for testing or custom profiles).
func DefaultPowerShellProfilePath() (string, error) {
	if override := strings.TrimSpace(os.Getenv("AUTOGIT_PS_PROFILE")); override != "" {
		abs, err := filepath.Abs(override)
		if err != nil {
			return "", fmt.Errorf("resolve AUTOGIT_PS_PROFILE %q: %w", override, err)
		}
		return filepath.Clean(abs), nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	if runtime.GOOS == "windows" {
		return filepath.Clean(filepath.Join(userHome, "Documents", "WindowsPowerShell", "Microsoft.PowerShell_profile.ps1")), nil
	}
	return filepath.Clean(filepath.Join(userHome, ".config", "powershell", "Microsoft.PowerShell_profile.ps1")), nil
}

// RenderPowerShellScript returns the embedded PowerShell hook configured with binaryPath.
func RenderPowerShellScript(binaryPath string) string {
	bin := strings.TrimSpace(binaryPath)
	if bin == "" {
		bin = "autogit"
	}
	escaped := escapePowerShellSingleQuoted(bin)
	return strings.ReplaceAll(powerShellScriptTemplate, "__AUTOGIT_BINARY__", escaped)
}

// RenderProfileBlock builds the idempotent managed block that dot-sources scriptPath
// only when the file exists so deleting the script never breaks the user's shell.
func RenderProfileBlock(scriptPath string) string {
	escaped := escapePowerShellSingleQuoted(filepath.Clean(scriptPath))
	return strings.Join([]string{
		BlockStartMarker,
		fmt.Sprintf("if (Test-Path -LiteralPath '%s') {", escaped),
		fmt.Sprintf("    . '%s'", escaped),
		"}",
		BlockEndMarker,
	}, "\n")
}

// HasManagedBlock reports whether content already contains the AutoGit managed block markers.
func HasManagedBlock(content string) bool {
	startIdx := strings.Index(content, BlockStartMarker)
	if startIdx < 0 {
		return false
	}
	endIdx := strings.Index(content[startIdx:], BlockEndMarker)
	return endIdx >= 0
}

// UpsertManagedBlock inserts or replaces the managed block in existingContent while
// preserving all user content outside the markers verbatim.
func UpsertManagedBlock(existingContent, block string) (string, bool) {
	newline := detectLineEnding(existingContent)
	normalizedBlock := normalizeLineEndings(strings.TrimSpace(block), newline)

	startIdx := strings.Index(existingContent, BlockStartMarker)
	if startIdx >= 0 {
		relEnd := strings.Index(existingContent[startIdx:], BlockEndMarker)
		if relEnd >= 0 {
			endIdx := startIdx + relEnd + len(BlockEndMarker)
			updated := existingContent[:startIdx] + normalizedBlock + existingContent[endIdx:]
			if updated == existingContent {
				return existingContent, false
			}
			return updated, true
		}
	}

	if existingContent == "" {
		return normalizedBlock + newline, true
	}

	sep := newline + newline
	if strings.HasSuffix(existingContent, newline+newline) {
		sep = ""
	} else if strings.HasSuffix(existingContent, newline) {
		sep = newline
	}
	return existingContent + sep + normalizedBlock + newline, true
}

// RemoveManagedBlock deletes only the managed block from existingContent without
// disturbing surrounding user profile lines.
func RemoveManagedBlock(existingContent string) (string, bool) {
	startIdx := strings.Index(existingContent, BlockStartMarker)
	if startIdx < 0 {
		return existingContent, false
	}
	relEnd := strings.Index(existingContent[startIdx:], BlockEndMarker)
	if relEnd < 0 {
		return existingContent, false
	}
	endIdx := startIdx + relEnd + len(BlockEndMarker)

	before := existingContent[:startIdx]
	after := existingContent[endIdx:]

	// Strip trailing newline immediately after BlockEndMarker.
	if strings.HasPrefix(after, "\r\n") {
		after = after[2:]
	} else if strings.HasPrefix(after, "\n") {
		after = after[1:]
	}

	// Collapse an extra blank separator line left between before and after.
	before = strings.TrimRight(before, "\r\n")
	after = strings.TrimLeft(after, "\r\n")

	newline := detectLineEnding(existingContent)
	switch {
	case before == "" && after == "":
		return "", true
	case before == "":
		return after, true
	case after == "":
		return before + newline, true
	default:
		return before + newline + newline + after, true
	}
}

func escapePowerShellSingleQuoted(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func detectLineEnding(s string) string {
	if strings.Contains(s, "\r\n") {
		return "\r\n"
	}
	if runtime.GOOS == "windows" && s == "" {
		return "\r\n"
	}
	return "\n"
}

func normalizeLineEndings(s, newline string) string {
	lf := strings.ReplaceAll(s, "\r\n", "\n")
	if newline == "\r\n" {
		return strings.ReplaceAll(lf, "\n", "\r\n")
	}
	return lf
}
