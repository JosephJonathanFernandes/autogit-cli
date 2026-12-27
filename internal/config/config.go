package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultFileName is the default configuration file name in a project root.
const DefaultFileName = ".autogit.json"

// Config holds all AutoGit configuration settings.
type Config struct {
	Watch                    []string           `json:"watch"`
	Ignore                   []string           `json:"ignore"`
	SensitivePatterns        []string           `json:"sensitive_patterns,omitempty"`
	DebounceSeconds          int                `json:"debounce_seconds"`
	MaxWaitSeconds           int                `json:"max_wait_seconds,omitempty"`
	MinCommitIntervalSeconds int                `json:"min_commit_interval_seconds,omitempty"`
	MaxFileSizeMB            int                `json:"max_file_size_mb,omitempty"`
	AutoCommit               bool               `json:"auto_commit"`
	AutoPush                 bool               `json:"auto_push"`
	PullBeforePush           string             `json:"pull_before_push,omitempty"`
	RequireConfirmation      bool               `json:"require_confirmation"`
	Remote                   string             `json:"remote"`
	Branch                   string             `json:"branch"`
	ProtectedBranches        []string           `json:"protected_branches,omitempty"`
	CommitPrefix             string             `json:"commit_prefix"`
	CommitTemplate           string             `json:"commit_template,omitempty"`
	RetryAttempts            int                `json:"retry_attempts"`
	Checks                   ChecksConfig       `json:"checks,omitempty"`
	Notifications            NotificationConfig `json:"notifications,omitempty"`
	AI                       AIConfig           `json:"ai,omitempty"`
	Memory                   MemoryConfig       `json:"memory,omitempty"`
}

// ChecksConfig configures optional pre-commit validation commands run after staging.
type ChecksConfig struct {
	Enabled        bool     `json:"enabled,omitempty"`
	Commands       []string `json:"commands,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
}

// NotificationConfig configures optional desktop notifications and webhook hooks.
type NotificationConfig struct {
	Desktop    bool     `json:"desktop,omitempty"`
	WebhookURL string   `json:"webhook_url,omitempty"`
	OnEvents   []string `json:"on_events,omitempty"`
}

// AIConfig configures the optional, opt-in AI commit message generator.
// API keys are never stored in config; only the environment variable name is specified.
type AIConfig struct {
	Enabled        bool   `json:"enabled,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Endpoint       string `json:"endpoint,omitempty"`
	Model          string `json:"model,omitempty"`
	APIKeyEnv      string `json:"api_key_env,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// MemoryConfig configures the optional RepoMemory subsystem.
// Disabled by default so existing AutoGit behavior is unchanged unless explicitly enabled.
type MemoryConfig struct {
	Enabled   bool                  `json:"enabled,omitempty"`
	Capture   MemoryCaptureConfig   `json:"capture,omitempty"`
	Storage   MemoryStorageConfig   `json:"storage,omitempty"`
	Privacy   MemoryPrivacyConfig   `json:"privacy,omitempty"`
	Retention MemoryRetentionConfig `json:"retention,omitempty"`
}

// MemoryCaptureConfig controls which shell integrations capture commands into RepoMemory.
type MemoryCaptureConfig struct {
	PowerShell bool `json:"powershell,omitempty"`
	Bash       bool `json:"bash,omitempty"`
	Zsh        bool `json:"zsh,omitempty"`
}

// MemoryStorageConfig configures where RepoMemory persists captured command history.
type MemoryStorageConfig struct {
	Type string `json:"type,omitempty"`
	Path string `json:"path,omitempty"`
}

// MemoryPrivacyConfig controls secret redaction, command truncation, and exclusions.
type MemoryPrivacyConfig struct {
	RedactSecrets    bool     `json:"redact_secrets,omitempty"`
	ExcludeSensitive bool     `json:"exclude_sensitive,omitempty"`
	MaxCommandLength int      `json:"max_command_length,omitempty"`
	ExcludePatterns  []string `json:"exclude_patterns,omitempty"`
}

// MemoryRetentionConfig configures optional age-based pruning for stored commands.
type MemoryRetentionConfig struct {
	Enabled    bool `json:"enabled,omitempty"`
	MaxAgeDays int  `json:"max_age_days,omitempty"`
}

// SettingDoc describes a single configuration field for display in `autogit config`.
type SettingDoc struct {
	Key         string
	Description string
	Default     string
}

// DefaultIgnorePatterns returns the built-in ignore list.
func DefaultIgnorePatterns() []string {
	return []string{
		".git",
		"node_modules",
		"vendor",
		".venv",
		"venv",
		"__pycache__",
		"dist",
		"build",
	}
}

// DefaultSensitivePatterns returns the built-in sensitive file patterns.
func DefaultSensitivePatterns() []string {
	return []string{
		".env",
		".env.*",
		"*.pem",
		"*.key",
		"*.p12",
		"*.pfx",
		"id_rsa",
		"id_ed25519",
		"*credentials*",
		"*secret*",
		".npmrc",
		".netrc",
	}
}

// Default returns a Config populated with safe default values.
func Default() Config {
	return Config{
		Watch:                    []string{"."},
		Ignore:                   DefaultIgnorePatterns(),
		SensitivePatterns:        DefaultSensitivePatterns(),
		DebounceSeconds:          5,
		MaxWaitSeconds:           0,
		MinCommitIntervalSeconds: 0,
		MaxFileSizeMB:            50,
		AutoCommit:               true,
		AutoPush:                 true,
		PullBeforePush:           "",
		RequireConfirmation:      false,
		Remote:                   "origin",
		Branch:                   "",
		CommitPrefix:             "",
		CommitTemplate:           "",
		RetryAttempts:            3,
		Checks: ChecksConfig{
			Enabled:        false,
			TimeoutSeconds: 60,
		},
		Notifications: NotificationConfig{
			Desktop:  false,
			OnEvents: []string{"push_failed", "paused"},
		},
		AI: AIConfig{
			Enabled:        false,
			Provider:       "ollama",
			Endpoint:       "http://localhost:11434/api/generate",
			Model:          "llama3.2",
			TimeoutSeconds: 15,
		},
		Memory: MemoryConfig{
			Enabled: false,
			Capture: MemoryCaptureConfig{
				PowerShell: false,
				Bash:       false,
				Zsh:        false,
			},
			Storage: MemoryStorageConfig{
				Type: "sqlite",
				Path: "",
			},
			Privacy: MemoryPrivacyConfig{
				RedactSecrets:    true,
				ExcludeSensitive: false,
				MaxCommandLength: 4096,
			},
			Retention: MemoryRetentionConfig{
				Enabled:    false,
				MaxAgeDays: 0,
			},
		},
	}
}

// Load reads and parses a JSON configuration file from path.
// Any omitted fields inherit values from Default().
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}

	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %q: %w", path, err)
	}

	// Ensure default ignore list always includes .git if ignore wasn't explicitly set to nil.
	if cfg.Ignore == nil {
		cfg.Ignore = DefaultIgnorePatterns()
	}
	if cfg.SensitivePatterns == nil {
		cfg.SensitivePatterns = DefaultSensitivePatterns()
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid config %q: %w", path, err)
	}
	return cfg, nil
}

// Save writes the configuration as formatted JSON to path.
func (c Config) Save(path string) error {
	if err := c.Validate(); err != nil {
		return fmt.Errorf("cannot save invalid config: %w", err)
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write config %q: %w", path, err)
	}
	return nil
}

// Validate checks that all configuration fields contain safe, supported values.
func (c Config) Validate() error {
	var errs []error

	if len(c.Watch) == 0 {
		errs = append(errs, errors.New("watch must contain at least one path"))
	}
	for _, w := range c.Watch {
		trimmed := strings.TrimSpace(w)
		if trimmed == "" {
			errs = append(errs, errors.New("watch paths must not be empty"))
			continue
		}
		if filepath.IsAbs(trimmed) {
			errs = append(errs, fmt.Errorf("watch path %q must be relative to the project root", w))
			continue
		}
		cleaned := filepath.Clean(trimmed)
		if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
			errs = append(errs, fmt.Errorf("watch path %q must not escape the project root", w))
		}
	}

	if c.DebounceSeconds < 1 {
		errs = append(errs, fmt.Errorf("debounce_seconds must be >= 1, got %d", c.DebounceSeconds))
	}

	if c.MaxWaitSeconds < 0 {
		errs = append(errs, fmt.Errorf("max_wait_seconds must be >= 0, got %d", c.MaxWaitSeconds))
	} else if c.MaxWaitSeconds > 0 && c.MaxWaitSeconds < c.DebounceSeconds {
		errs = append(errs, fmt.Errorf("max_wait_seconds (%d) must be >= debounce_seconds (%d) when enabled", c.MaxWaitSeconds, c.DebounceSeconds))
	}

	if c.MinCommitIntervalSeconds < 0 {
		errs = append(errs, fmt.Errorf("min_commit_interval_seconds must be >= 0, got %d", c.MinCommitIntervalSeconds))
	}

	if c.MaxFileSizeMB < 0 {
		errs = append(errs, fmt.Errorf("max_file_size_mb must be >= 0, got %d", c.MaxFileSizeMB))
	}

	if pbp := strings.TrimSpace(c.PullBeforePush); pbp != "" && pbp != "ff-only" {
		errs = append(errs, fmt.Errorf("pull_before_push must be \"\" or \"ff-only\", got %q", c.PullBeforePush))
	}

	if c.RetryAttempts < 0 || c.RetryAttempts > 10 {
		errs = append(errs, fmt.Errorf("retry_attempts must be between 0 and 10, got %d", c.RetryAttempts))
	}

	if c.AutoPush && strings.TrimSpace(c.Remote) == "" {
		errs = append(errs, errors.New("remote must not be empty when auto_push is true"))
	}

	if strings.ContainsAny(c.Branch, " \t\r\n") {
		errs = append(errs, fmt.Errorf("branch %q must not contain whitespace", c.Branch))
	}

	if strings.ContainsAny(c.Remote, " \t\r\n") {
		errs = append(errs, fmt.Errorf("remote %q must not contain whitespace", c.Remote))
	}

	if c.Checks.Enabled {
		if len(c.Checks.Commands) == 0 {
			errs = append(errs, errors.New("checks.commands must contain at least one command when checks.enabled is true"))
		}
		for _, cmd := range c.Checks.Commands {
			if strings.TrimSpace(cmd) == "" {
				errs = append(errs, errors.New("checks.commands entries must not be empty"))
			}
		}
		if c.Checks.TimeoutSeconds < 1 || c.Checks.TimeoutSeconds > 600 {
			errs = append(errs, fmt.Errorf("checks.timeout_seconds must be between 1 and 600, got %d", c.Checks.TimeoutSeconds))
		}
	}

	if url := strings.TrimSpace(c.Notifications.WebhookURL); url != "" {
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			errs = append(errs, fmt.Errorf("notifications.webhook_url %q must start with http:// or https://", url))
		}
	}

	if c.AI.Enabled {
		provider := strings.ToLower(strings.TrimSpace(c.AI.Provider))
		if provider != "ollama" && provider != "openai_compatible" {
			errs = append(errs, fmt.Errorf("ai.provider must be \"ollama\" or \"openai_compatible\", got %q", c.AI.Provider))
		}
		endpoint := strings.TrimSpace(c.AI.Endpoint)
		if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
			errs = append(errs, fmt.Errorf("ai.endpoint %q must start with http:// or https://", c.AI.Endpoint))
		}
		if strings.TrimSpace(c.AI.Model) == "" {
			errs = append(errs, errors.New("ai.model must not be empty when ai.enabled is true"))
		}
		if c.AI.TimeoutSeconds < 1 || c.AI.TimeoutSeconds > 120 {
			errs = append(errs, fmt.Errorf("ai.timeout_seconds must be between 1 and 120, got %d", c.AI.TimeoutSeconds))
		}
	}

	if st := strings.ToLower(strings.TrimSpace(c.Memory.Storage.Type)); st != "" && st != "sqlite" {
		errs = append(errs, fmt.Errorf("memory.storage.type must be \"sqlite\", got %q", c.Memory.Storage.Type))
	}
	if c.Memory.Privacy.MaxCommandLength < 0 {
		errs = append(errs, fmt.Errorf("memory.privacy.max_command_length must be >= 0, got %d", c.Memory.Privacy.MaxCommandLength))
	}
	if c.Memory.Retention.MaxAgeDays < 0 {
		errs = append(errs, fmt.Errorf("memory.retention.max_age_days must be >= 0, got %d", c.Memory.Retention.MaxAgeDays))
	} else if c.Memory.Retention.Enabled && c.Memory.Retention.MaxAgeDays < 1 {
		errs = append(errs, fmt.Errorf("memory.retention.max_age_days must be >= 1 when memory.retention.enabled is true, got %d", c.Memory.Retention.MaxAgeDays))
	}

	return errors.Join(errs...)
}

// SettingsDocs returns human-readable explanations of every configuration key.
func SettingsDocs() []SettingDoc {
	return []SettingDoc{
		{
			Key:         "watch",
			Description: "Relative directories or files to monitor inside the project root.",
			Default:     `["."]`,
		},
		{
			Key:         "ignore",
			Description: "Directory names, file names, or glob patterns to exclude from watching and staging.",
			Default:     `[".git","node_modules","vendor",".venv","venv","__pycache__","dist","build"]`,
		},
		{
			Key:         "sensitive_patterns",
			Description: "Patterns for secrets/credentials that AutoGit will never automatically stage or commit.",
			Default:     `[".env",".env.*","*.pem","*.key","*.p12","*.pfx","id_rsa","id_ed25519","*credentials*","*secret*",".npmrc",".netrc"]`,
		},
		{
			Key:         "debounce_seconds",
			Description: "Seconds to wait after the last file event before running a Git cycle (minimum 1).",
			Default:     "5",
		},
		{
			Key:         "max_wait_seconds",
			Description: "Maximum seconds to hold pending edits before forcing a commit batch (0 disables).",
			Default:     "0",
		},
		{
			Key:         "min_commit_interval_seconds",
			Description: "Minimum cooldown seconds between consecutive automated commits (0 disables).",
			Default:     "0",
		},
		{
			Key:         "max_file_size_mb",
			Description: "Skip staging files larger than this size in MB to prevent accidental huge commits (0 disables).",
			Default:     "50",
		},
		{
			Key:         "auto_commit",
			Description: "Automatically create a commit after staging eligible changes.",
			Default:     "true",
		},
		{
			Key:         "auto_push",
			Description: "Automatically push created commits to the configured remote and branch.",
			Default:     "true",
		},
		{
			Key:         "pull_before_push",
			Description: "Optional safe sync before pushing: \"\" (disabled) or \"ff-only\" (fast-forward only).",
			Default:     `""`,
		},
		{
			Key:         "require_confirmation",
			Description: "Prompt for confirmation with the generated commit message before committing.",
			Default:     "false",
		},
		{
			Key:         "remote",
			Description: "Git remote name to push commits to.",
			Default:     `"origin"`,
		},
		{
			Key:         "branch",
			Description: "Target branch name. Leave empty to use the current Git branch.",
			Default:     `""`,
		},
		{
			Key:         "protected_branches",
			Description: "Branch names or globs (e.g. main, release/*) where automated commits are paused.",
			Default:     `[]`,
		},
		{
			Key:         "commit_prefix",
			Description: "Optional prefix prepended to generated commit messages (e.g. \"[PROJ-123] \").",
			Default:     `""`,
		},
		{
			Key:         "commit_template",
			Description: "Optional template supporting {prefix}, {type}, {scope}, {scope_parens}, {subject}, {files_count}.",
			Default:     `""`,
		},
		{
			Key:         "retry_attempts",
			Description: "Maximum retry attempts for transient push failures (0-10).",
			Default:     "3",
		},
		{
			Key:         "checks.enabled",
			Description: "Run pre-commit validation commands after staging; failures unstage files safely.",
			Default:     "false",
		},
		{
			Key:         "checks.commands",
			Description: "List of shell commands run before committing when checks.enabled is true.",
			Default:     `[]`,
		},
		{
			Key:         "checks.timeout_seconds",
			Description: "Per-command timeout in seconds for pre-commit safety checks (1-600).",
			Default:     "60",
		},
		{
			Key:         "notifications.desktop",
			Description: "Enable native desktop notifications on selected AutoGit events.",
			Default:     "false",
		},
		{
			Key:         "notifications.webhook_url",
			Description: "Optional HTTP/HTTPS webhook URL receiving JSON event payloads.",
			Default:     `""`,
		},
		{
			Key:         "notifications.on_events",
			Description: "Event names that trigger notifications: push_failed, paused, commit, error.",
			Default:     `["push_failed","paused"]`,
		},
		{
			Key:         "ai.enabled",
			Description: "Enable opt-in AI commit message generation (falls back to deterministic on error).",
			Default:     "false",
		},
		{
			Key:         "ai.provider",
			Description: "AI backend provider: \"ollama\" or \"openai_compatible\".",
			Default:     `"ollama"`,
		},
		{
			Key:         "ai.endpoint",
			Description: "HTTP/HTTPS endpoint URL for the configured AI provider.",
			Default:     `"http://localhost:11434/api/generate"`,
		},
		{
			Key:         "ai.model",
			Description: "Model identifier sent to the AI provider.",
			Default:     `"llama3.2"`,
		},
		{
			Key:         "ai.api_key_env",
			Description: "Optional environment variable name holding the Bearer API key (never stored in JSON).",
			Default:     `""`,
		},
		{
			Key:         "ai.timeout_seconds",
			Description: "Request timeout in seconds for AI commit message generation (1-120).",
			Default:     "15",
		},
		{
			Key:         "memory.enabled",
			Description: "Enable optional RepoMemory local command history tracking.",
			Default:     "false",
		},
		{
			Key:         "memory.capture.powershell",
			Description: "Allow PowerShell shell integration to capture completed commands into RepoMemory.",
			Default:     "false",
		},
		{
			Key:         "memory.storage.type",
			Description: "Storage backend for RepoMemory (currently only \"sqlite\").",
			Default:     `"sqlite"`,
		},
		{
			Key:         "memory.storage.path",
			Description: "Optional override path for the RepoMemory SQLite database (defaults to ~/.autogit/memory.db).",
			Default:     `""`,
		},
		{
			Key:         "memory.privacy.redact_secrets",
			Description: "Redact detected secret values from captured commands before storage.",
			Default:     "true",
		},
		{
			Key:         "memory.privacy.exclude_sensitive",
			Description: "Drop commands completely instead of storing redacted versions when secrets are detected.",
			Default:     "false",
		},
		{
			Key:         "memory.privacy.max_command_length",
			Description: "Maximum character length stored per captured command (0 disables truncation).",
			Default:     "4096",
		},
		{
			Key:         "memory.privacy.exclude_patterns",
			Description: "Additional patterns of commands to exclude from RepoMemory capture.",
			Default:     `[]`,
		},
		{
			Key:         "memory.retention.enabled",
			Description: "Enable age-based pruning of stored RepoMemory commands.",
			Default:     "false",
		},
		{
			Key:         "memory.retention.max_age_days",
			Description: "Maximum age in days to retain commands when memory.retention.enabled is true.",
			Default:     "0",
		},
	}
}
