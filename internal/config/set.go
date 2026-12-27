package config

import (
	"fmt"
	"strconv"
	"strings"
)

// SetValue updates a configuration field by dotted key name, parsing rawVal appropriately
// and validating the resulting Config before returning nil.
func SetValue(cfg *Config, key, rawVal string) error {
	if cfg == nil {
		return fmt.Errorf("config must not be nil")
	}
	normKey := strings.ToLower(strings.TrimSpace(key))
	trimmed := strings.TrimSpace(rawVal)

	parseBool := func() (bool, error) {
		v, err := strconv.ParseBool(trimmed)
		if err != nil {
			return false, fmt.Errorf("invalid boolean for %s: %q (use true/false)", key, rawVal)
		}
		return v, nil
	}
	parseInt := func() (int, error) {
		v, err := strconv.Atoi(trimmed)
		if err != nil {
			return 0, fmt.Errorf("invalid integer for %s: %q", key, rawVal)
		}
		return v, nil
	}
	parseList := func() []string {
		if trimmed == "" {
			return nil
		}
		parts := strings.Split(rawVal, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	}

	next := *cfg
	switch normKey {
	case "debounce_seconds":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.DebounceSeconds = v
	case "max_wait_seconds":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.MaxWaitSeconds = v
	case "min_commit_interval_seconds":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.MinCommitIntervalSeconds = v
	case "max_file_size_mb":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.MaxFileSizeMB = v
	case "auto_commit":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.AutoCommit = v
	case "auto_push":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.AutoPush = v
	case "pull_before_push":
		next.PullBeforePush = trimmed
	case "require_confirmation":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.RequireConfirmation = v
	case "remote":
		next.Remote = trimmed
	case "branch":
		next.Branch = trimmed
	case "protected_branches":
		next.ProtectedBranches = parseList()
	case "commit_prefix":
		next.CommitPrefix = rawVal
	case "commit_template":
		next.CommitTemplate = rawVal
	case "retry_attempts":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.RetryAttempts = v
	case "checks.enabled":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.Checks.Enabled = v
	case "checks.timeout_seconds":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.Checks.TimeoutSeconds = v
	case "notifications.desktop":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.Notifications.Desktop = v
	case "notifications.webhook_url":
		next.Notifications.WebhookURL = trimmed
	case "notifications.on_events":
		next.Notifications.OnEvents = parseList()
	case "ai.enabled":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.AI.Enabled = v
	case "ai.provider":
		next.AI.Provider = trimmed
	case "ai.endpoint":
		next.AI.Endpoint = trimmed
	case "ai.model":
		next.AI.Model = trimmed
	case "ai.api_key_env":
		next.AI.APIKeyEnv = trimmed
	case "ai.timeout_seconds":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.AI.TimeoutSeconds = v
	case "memory.enabled":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.Memory.Enabled = v
	case "memory.capture.powershell":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.Memory.Capture.PowerShell = v
	case "memory.storage.type":
		next.Memory.Storage.Type = trimmed
	case "memory.storage.path":
		next.Memory.Storage.Path = trimmed
	case "memory.privacy.redact_secrets":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.Memory.Privacy.RedactSecrets = v
	case "memory.privacy.exclude_sensitive":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.Memory.Privacy.ExcludeSensitive = v
	case "memory.privacy.max_command_length":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.Memory.Privacy.MaxCommandLength = v
	case "memory.privacy.exclude_patterns":
		next.Memory.Privacy.ExcludePatterns = parseList()
	case "memory.retention.enabled":
		v, err := parseBool()
		if err != nil {
			return err
		}
		next.Memory.Retention.Enabled = v
	case "memory.retention.max_age_days":
		v, err := parseInt()
		if err != nil {
			return err
		}
		next.Memory.Retention.MaxAgeDays = v
	default:
		return fmt.Errorf("unknown or unsupported config key %q", key)
	}

	if err := next.Validate(); err != nil {
		return err
	}
	*cfg = next
	return nil
}
