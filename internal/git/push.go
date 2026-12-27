package git

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// PushErrorKind categorizes Git push failures for safe handling and retry decisions.
type PushErrorKind string

const (
	PushErrAuth           PushErrorKind = "authentication"
	PushErrNonFastForward PushErrorKind = "non_fast_forward"
	PushErrNetwork        PushErrorKind = "network"
	PushErrNoRemote       PushErrorKind = "no_remote"
	PushErrUnknown        PushErrorKind = "unknown"
)

// PushError provides structured failure information without ever discarding local commits.
type PushError struct {
	Kind      PushErrorKind
	Retryable bool
	Message   string
	Stderr    string
	Hint      string
}

func (e *PushError) Error() string {
	if e.Hint != "" {
		return fmt.Sprintf("push failed (%s): %s — %s", e.Kind, e.Message, e.Hint)
	}
	return fmt.Sprintf("push failed (%s): %s", e.Kind, e.Message)
}

// PushOptions controls bounded exponential backoff retries for transient push errors.
type PushOptions struct {
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
	OnRetry    func(attempt int, delay time.Duration, err *PushError)
}

// ClassifyPushError inspects git push stderr output and categorizes the error.
func ClassifyPushError(stderr string) *PushError {
	lower := strings.ToLower(stderr)
	trimmed := strings.TrimSpace(stderr)

	switch {
	case strings.Contains(lower, "non-fast-forward") ||
		strings.Contains(lower, "fetch first") ||
		strings.Contains(lower, "tip of your current branch is behind") ||
		(strings.Contains(lower, "rejected") && strings.Contains(lower, "updates were rejected")):
		return &PushError{
			Kind:      PushErrNonFastForward,
			Retryable: false,
			Message:   "remote contains commits that are not present locally",
			Stderr:    trimmed,
			Hint:      "local commit is preserved; run 'git pull --rebase' or merge manually before pushing",
		}

	case strings.Contains(lower, "authentication failed") ||
		strings.Contains(lower, "could not read username") ||
		strings.Contains(lower, "could not read password") ||
		strings.Contains(lower, "terminal prompts disabled") ||
		strings.Contains(lower, "permission denied (publickey)") ||
		strings.Contains(lower, "access denied") ||
		strings.Contains(lower, "403") ||
		strings.Contains(lower, "401") ||
		strings.Contains(lower, "invalid credentials"):
		return &PushError{
			Kind:      PushErrAuth,
			Retryable: false,
			Message:   "Git authentication failed",
			Stderr:    trimmed,
			Hint:      "local commit is preserved; verify your Git credential helper, SSH key, or access token",
		}

	case strings.Contains(lower, "does not appear to be a git repository") ||
		strings.Contains(lower, "no such remote") ||
		strings.Contains(lower, "repository not found"):
		return &PushError{
			Kind:      PushErrNoRemote,
			Retryable: false,
			Message:   "configured remote repository was not found",
			Stderr:    trimmed,
			Hint:      "local commit is preserved; check 'git remote -v' and '.autogit.json'",
		}

	case strings.Contains(lower, "could not resolve host") ||
		strings.Contains(lower, "connection timed out") ||
		strings.Contains(lower, "connection reset") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "network is unreachable") ||
		strings.Contains(lower, "unable to access") ||
		strings.Contains(lower, "temporary failure") ||
		strings.Contains(lower, "failed to connect") ||
		strings.Contains(lower, "rpc failed") ||
		strings.Contains(lower, "http 500") ||
		strings.Contains(lower, "http 502") ||
		strings.Contains(lower, "http 503") ||
		strings.Contains(lower, "http 504"):
		return &PushError{
			Kind:      PushErrNetwork,
			Retryable: true,
			Message:   "transient network error while contacting remote",
			Stderr:    trimmed,
			Hint:      "local commit is preserved; AutoGit will retry transient network errors",
		}

	default:
		return &PushError{
			Kind:      PushErrUnknown,
			Retryable: false,
			Message:   firstLine(trimmed, "git push returned an error"),
			Stderr:    trimmed,
			Hint:      "local commit is preserved; inspect the error details and push manually if needed",
		}
	}
}

// PushWithRetry pushes the local branch to remote without ever force pushing.
// Only transient retryable errors are retried using bounded exponential backoff.
func (r *Repository) PushWithRetry(ctx context.Context, remote, branch string, opts PushOptions) error {
	if opts.BaseDelay <= 0 {
		opts.BaseDelay = 2 * time.Second
	}
	if opts.MaxDelay <= 0 {
		opts.MaxDelay = 30 * time.Second
	}
	if opts.MaxRetries < 0 {
		opts.MaxRetries = 0
	}

	var lastErr *PushError
	totalAttempts := opts.MaxRetries + 1
	for attempt := 1; attempt <= totalAttempts; attempt++ {
		_, stderr, err := r.run(ctx, "push", remote, branch)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		lastErr = ClassifyPushError(stderr)
		if !lastErr.Retryable || attempt == totalAttempts {
			return lastErr
		}

		delay := backoffDelay(opts.BaseDelay, opts.MaxDelay, attempt-1)
		if opts.OnRetry != nil {
			opts.OnRetry(attempt, delay, lastErr)
		}

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return lastErr
}

func backoffDelay(base, maxDelay time.Duration, retryIndex int) time.Duration {
	delay := base
	for i := 0; i < retryIndex; i++ {
		delay *= 2
		if delay >= maxDelay {
			return maxDelay
		}
	}
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

func firstLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}
