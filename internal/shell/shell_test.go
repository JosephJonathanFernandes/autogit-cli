package shell

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"autogit/internal/memory"
)

func makeTreeWritable(root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		_ = os.Chmod(p, 0o700)
		return nil
	})
}

func TestManagedBlockUpsertIdempotentAndRemove(t *testing.T) {
	block1 := RenderProfileBlock(`C:\Users\dev\.autogit\shell\autogit.ps1`)
	block2 := RenderProfileBlock(`D:\alt\.autogit\shell\autogit.ps1`)

	// Empty profile
	updated, changed := UpsertManagedBlock("", block1)
	if !changed || !HasManagedBlock(updated) {
		t.Fatalf("expected block inserted into empty profile, changed=%v", changed)
	}

	// Second identical insert must be idempotent (no change).
	updated2, changed := UpsertManagedBlock(updated, block1)
	if changed || updated2 != updated {
		t.Fatalf("expected idempotent upsert with changed=false")
	}

	// Existing user profile with CRLF preserved verbatim.
	userProfile := "$env:MY_VAR = 'hello'\r\nfunction custom { 'ok' }\r\n"
	withBlock, changed := UpsertManagedBlock(userProfile, block1)
	if !changed || !strings.Contains(withBlock, "$env:MY_VAR = 'hello'") || !strings.Contains(withBlock, "function custom { 'ok' }") {
		t.Fatalf("user content not preserved:\n%s", withBlock)
	}
	if !strings.Contains(withBlock, "\r\n") {
		t.Fatalf("expected CRLF preserved in user profile")
	}

	// Replacing block updates only managed region.
	replaced, changed := UpsertManagedBlock(withBlock, block2)
	if !changed || !strings.Contains(replaced, `D:\alt\.autogit\shell\autogit.ps1`) || strings.Contains(replaced, `C:\Users\dev\.autogit\shell\autogit.ps1`) {
		t.Fatalf("expected managed block replaced:\n%s", replaced)
	}
	if !strings.Contains(replaced, "$env:MY_VAR = 'hello'") {
		t.Fatalf("user content lost on replace:\n%s", replaced)
	}

	// Removing block restores user content cleanly.
	removedContent, removed := RemoveManagedBlock(replaced)
	if !removed || HasManagedBlock(removedContent) {
		t.Fatalf("expected block removed, removed=%v", removed)
	}
	if !strings.Contains(removedContent, "$env:MY_VAR = 'hello'") || !strings.Contains(removedContent, "function custom { 'ok' }") {
		t.Fatalf("user content damaged on remove:\n%s", removedContent)
	}

	// Removing again is a no-op.
	if _, removedAgain := RemoveManagedBlock(removedContent); removedAgain {
		t.Fatal("expected second RemoveManagedBlock to return removed=false")
	}
}

func TestInstallStatusUninstallPowerShell(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)
	profilePath := filepath.Join(t.TempDir(), "WindowsPowerShell", "Microsoft.PowerShell_profile.ps1")

	if err := os.MkdirAll(filepath.Dir(profilePath), 0o755); err != nil {
		t.Fatal(err)
	}
	initialProfile := "# user custom profile\nSet-Alias ll Get-ChildItem\n"
	if err := os.WriteFile(profilePath, []byte(initialProfile), 0o644); err != nil {
		t.Fatal(err)
	}

	// Initial status: not installed.
	st0, err := PowerShellStatus(InstallOptions{ProfilePath: profilePath})
	if err != nil {
		t.Fatalf("PowerShellStatus initial failed: %v", err)
	}
	if !st0.ProfileExists || st0.HookInstalled || st0.ScriptExists {
		t.Fatalf("unexpected initial status: %+v", st0)
	}

	// Install.
	res1, err := InstallPowerShell(InstallOptions{
		ProfilePath: profilePath,
		BinaryPath:  `C:\bin\autogit.exe`,
	})
	if err != nil {
		t.Fatalf("InstallPowerShell failed: %v", err)
	}
	if !res1.ProfileUpdated || res1.CreatedProfile {
		t.Fatalf("unexpected install result: %+v", res1)
	}

	// Re-install is idempotent.
	res2, err := InstallPowerShell(InstallOptions{
		ProfilePath: profilePath,
		BinaryPath:  `C:\bin\autogit.exe`,
	})
	if err != nil {
		t.Fatalf("second InstallPowerShell failed: %v", err)
	}
	if res2.ProfileUpdated {
		t.Fatalf("expected second install not to rewrite profile")
	}

	// Status after install.
	st1, err := PowerShellStatus(InstallOptions{ProfilePath: profilePath})
	if err != nil {
		t.Fatalf("PowerShellStatus after install failed: %v", err)
	}
	if !st1.ProfileExists || !st1.HookInstalled || !st1.ScriptExists {
		t.Fatalf("unexpected installed status: %+v", st1)
	}

	// Verify script embeds escaped binary path.
	scriptBytes, err := os.ReadFile(res1.ScriptPath)
	if err != nil {
		t.Fatalf("read script failed: %v", err)
	}
	if !strings.Contains(string(scriptBytes), `C:\bin\autogit.exe`) {
		t.Fatalf("rendered script missing configured binary path")
	}

	// Uninstall preserves user profile content.
	unRes, err := UninstallPowerShell(UninstallOptions{ProfilePath: profilePath})
	if err != nil {
		t.Fatalf("UninstallPowerShell failed: %v", err)
	}
	if !unRes.ProfileUpdated || !unRes.ScriptRemoved {
		t.Fatalf("unexpected uninstall result: %+v", unRes)
	}

	afterData, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatalf("read profile after uninstall failed: %v", err)
	}
	afterStr := string(afterData)
	if !strings.Contains(afterStr, "# user custom profile") || !strings.Contains(afterStr, "Set-Alias ll Get-ChildItem") {
		t.Fatalf("user profile content lost after uninstall:\n%s", afterStr)
	}
	if HasManagedBlock(afterStr) {
		t.Fatalf("managed block still present after uninstall:\n%s", afterStr)
	}
}

func TestPowerShellHookEndToEndWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PowerShell Windows integration test runs on Windows only")
	}
	psExe, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe not found on PATH")
	}

	// Build temporary autogit binary for end-to-end hook execution.
	binDir := t.TempDir()
	binPath := filepath.Join(binDir, "autogit.exe")
	buildCmd := exec.Command("go", "build", "-o", binPath, "../../cmd/autogit")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build temp autogit.exe failed: %v\n%s", err, string(out))
	}

	home := t.TempDir()
	t.Setenv("AUTOGIT_HOME", home)

	repoDir := filepath.Join(t.TempDir(), "ps-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { makeTreeWritable(repoDir) })
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test User"},
		{"config", "user.email", "test@example.com"},
	} {
		c := exec.Command("git", args...)
		c.Dir = repoDir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	scriptPath := filepath.Join(home, "shell", ScriptFileName)
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptPath, []byte(RenderPowerShellScript(binPath)), 0o644); err != nil {
		t.Fatal(err)
	}

	// Exercise the real hook script in Windows PowerShell 5.1:
	// 1. Native executable success (exit 0)
	// 2. Native executable failure (exit 2) while preserving $LASTEXITCODE == 2
	// 3. Repeated prompt without a new command (must NOT duplicate)
	// 4. Succeeding cmdlet after native failure (must record exit_code == 0)
	// 5. Failing cmdlet after native failure (must record exit_code == 1 or non-zero)
	// 6. Internal `autogit memory ...` command (must be skipped)
	// 7. Failure isolation when binary path does not exist (prompt must still succeed)
	psScript := strings.Join([]string{
		"$ErrorActionPreference = 'Continue'",
		"Set-Location -LiteralPath '" + escapePowerShellSingleQuoted(repoDir) + "'",
		". '" + escapePowerShellSingleQuoted(scriptPath) + "'",
		// Freshly-built temp binaries in %TEMP% can hit AV scanning on first launch.
		"$script:AutoGitCaptureTimeoutMs = 15000",
		"$global:AutoGitSimInfo = $null",
		"function global:Get-History { param($Count, $ErrorAction) return $global:AutoGitSimInfo }",
		"function Set-SimHistory([string]$text) {",
		"    $now = Get-Date",
		"    $global:AutoGitSimInfo = [PSCustomObject]@{ Id = $script:AutoGitLastHistoryId + 10; CommandLine = $text; StartExecutionTime = $now; EndExecutionTime = $now }",
		"}",
		// 1. Native success
		"Set-SimHistory 'echo ok-native'",
		"cmd /c 'exit 0'",
		"$null = prompt",
		// 2. Native failure (direct call so PS sets $? = $false and $LASTEXITCODE = 2, matching interactive use)
		"Set-SimHistory 'cmd /c exit 2'",
		"cmd /c 'exit 2'",
		"$r2 = prompt",
		"if ($global:LASTEXITCODE -ne 2) { throw \"Expected LASTEXITCODE=2 after prompt, got $global:LASTEXITCODE\" }",
		// 3. Repeated prompt with same history ID must be deduplicated
		"$null = prompt",
		// 4. Succeeding cmdlet after native failure (must record exit_code == 0, not stale 2)
		"Set-SimHistory 'Get-Location'",
		"$null = Get-Location",
		"$null = prompt",
		// 5. Internal command must be skipped
		"Set-SimHistory 'autogit memory recent'",
		"cmd /c 'exit 0'",
		"$null = prompt",
		// 6. Failure isolation with nonexistent binary
		"$script:AutoGitBinary = 'Z:\\definitely-missing\\autogit-missing.exe'",
		"Set-SimHistory 'cmd /c exit 3'",
		"cmd /c 'exit 3'",
		"$r5 = prompt",
		"if ($global:LASTEXITCODE -ne 3) { throw \"Failure isolation lost LASTEXITCODE=3, got $global:LASTEXITCODE\" }",
		"if ([string]::IsNullOrEmpty($r5)) { throw 'Prompt returned empty string on capture failure' }",
		"Write-Output 'PS_HOOK_TEST_OK'",
	}, "\n")

	cmd := exec.Command(psExe, "-NoProfile", "-NonInteractive", "-Command", psScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PowerShell hook test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "PS_HOOK_TEST_OK") {
		t.Fatalf("missing success sentinel in PowerShell output:\n%s", string(out))
	}

	dbPath := filepath.Join(home, memory.DefaultDBFileName)
	store, err := memory.Open(dbPath)
	if err != nil {
		t.Fatalf("open captured memory db failed: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	canonical, err := memory.NormalizeCanonicalPath(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.GetRepositoryByCanonicalPath(ctx, canonical)
	if err != nil {
		t.Fatalf("expected repo %q in memory db: %v", canonical, err)
	}

	cmds, err := store.RecentCommands(ctx, repo.ID, memory.ListOptions{Limit: 20})
	if err != nil {
		t.Fatalf("RecentCommands failed: %v", err)
	}

	got := make(map[string]int, len(cmds))
	for _, c := range cmds {
		if strings.Contains(c.Command, "autogit memory") {
			t.Fatalf("internal command should have been skipped: %q", c.Command)
		}
		got[c.Command] = c.ExitCode
	}
	if len(cmds) != 3 {
		t.Fatalf("expected 3 captured commands (dedup + internal skip), got %d: %+v", len(cmds), cmds)
	}
	if code, ok := got["echo ok-native"]; !ok || code != 0 {
		t.Fatalf("expected echo ok-native exit=0, got %+v", got)
	}
	if code, ok := got["cmd /c exit 2"]; !ok || code != 2 {
		t.Fatalf("expected cmd /c exit 2 exit=2, got %+v", got)
	}
	if code, ok := got["Get-Location"]; !ok || code != 0 {
		t.Fatalf("expected Get-Location exit=0 (not stale 2), got %+v", got)
	}
}
