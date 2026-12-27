package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"autogit/internal/config"
)

const maxCheckOutputLen = 400

// RunPreCommitChecks executes configured pre-commit validation commands sequentially in workDir.
// Each command runs with a bounded timeout; any failure returns a descriptive error.
func RunPreCommitChecks(ctx context.Context, workDir string, cfg config.ChecksConfig) error {
	if !cfg.Enabled || len(cfg.Commands) == 0 {
		return nil
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}

	for _, rawCmd := range cfg.Commands {
		cmdStr := strings.TrimSpace(rawCmd)
		if cmdStr == "" {
			continue
		}

		cmdCtx, cancel := context.WithTimeout(ctx, timeout)
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(cmdCtx, "cmd", "/C", cmdStr)
		} else {
			cmd = exec.CommandContext(cmdCtx, "sh", "-c", cmdStr)
		}
		cmd.Dir = workDir

		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out

		err := cmd.Run()
		ctxErr := cmdCtx.Err()
		cancel()

		if err != nil {
			snippet := strings.TrimSpace(out.String())
			if len(snippet) > maxCheckOutputLen {
				snippet = snippet[:maxCheckOutputLen] + "..."
			}
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				return fmt.Errorf("pre-commit check %q timed out after %s", cmdStr, timeout)
			}
			if snippet != "" {
				return fmt.Errorf("pre-commit check %q failed: %w (%s)", cmdStr, err, snippet)
			}
			return fmt.Errorf("pre-commit check %q failed: %w", cmdStr, err)
		}
	}
	return nil
}
