package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPosixInstallStatusUninstallBashAndZsh(t *testing.T) {
	for _, tc := range []struct {
		shell       string
		profileName string
		marker      string
	}{
		{"bash", ".bashrc", "PROMPT_COMMAND"},
		{"zsh", ".zshrc", "add-zsh-hook"},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			t.Setenv("AUTOGIT_HOME", t.TempDir())
			profilePath := filepath.Join(t.TempDir(), tc.profileName)
			initial := "# user shell config\nexport EDITOR=vim\n"
			if err := os.WriteFile(profilePath, []byte(initial), 0o644); err != nil {
				t.Fatal(err)
			}

			res, err := InstallShell(tc.shell, InstallOptions{
				ProfilePath: profilePath,
				BinaryPath:  "/usr/local/bin/autogit",
			})
			if err != nil {
				t.Fatalf("InstallShell(%s) failed: %v", tc.shell, err)
			}
			if !res.ProfileUpdated {
				t.Fatalf("expected ProfileUpdated=true")
			}

			// Re-install must be idempotent.
			res2, err := InstallShell(tc.shell, InstallOptions{
				ProfilePath: profilePath,
				BinaryPath:  "/usr/local/bin/autogit",
			})
			if err != nil || res2.ProfileUpdated {
				t.Fatalf("expected idempotent re-install, updated=%v err=%v", res2.ProfileUpdated, err)
			}

			scriptData, err := os.ReadFile(res.ScriptPath)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(scriptData), "/usr/local/bin/autogit") || !strings.Contains(string(scriptData), tc.marker) {
				t.Fatalf("rendered %s script missing expected markers:\n%s", tc.shell, string(scriptData))
			}

			st, err := GetShellStatus(tc.shell, InstallOptions{ProfilePath: profilePath})
			if err != nil || !st.HookInstalled || !st.ScriptExists || st.Shell != tc.shell {
				t.Fatalf("unexpected status: %+v err=%v", st, err)
			}

			un, err := UninstallShell(tc.shell, UninstallOptions{ProfilePath: profilePath})
			if err != nil || !un.ProfileUpdated || !un.ScriptRemoved {
				t.Fatalf("unexpected uninstall: %+v err=%v", un, err)
			}

			after, err := os.ReadFile(profilePath)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(after), "export EDITOR=vim") || HasManagedBlock(string(after)) {
				t.Fatalf("user content lost or managed block lingered:\n%s", string(after))
			}
		})
	}
}
