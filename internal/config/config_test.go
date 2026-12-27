package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultIsValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Default() failed validation: %v", err)
	}
	if len(cfg.Watch) != 1 || cfg.Watch[0] != "." {
		t.Fatalf("unexpected default Watch: %v", cfg.Watch)
	}
	if cfg.DebounceSeconds != 5 {
		t.Fatalf("expected DebounceSeconds=5, got %d", cfg.DebounceSeconds)
	}
	if !cfg.AutoCommit || !cfg.AutoPush || cfg.RequireConfirmation {
		t.Fatalf("unexpected default booleans: %+v", cfg)
	}
	if cfg.Remote != "origin" || cfg.Branch != "" || cfg.RetryAttempts != 3 {
		t.Fatalf("unexpected default git settings: %+v", cfg)
	}
	if len(cfg.SensitivePatterns) == 0 {
		t.Fatal("expected non-empty default SensitivePatterns")
	}
	if cfg.Memory.Enabled {
		t.Fatal("expected Memory.Enabled to be false by default")
	}
	if cfg.Memory.Capture.PowerShell || cfg.Memory.Capture.Bash || cfg.Memory.Capture.Zsh {
		t.Fatalf("expected all Memory.Capture flags false by default, got %+v", cfg.Memory.Capture)
	}
	if cfg.Memory.Storage.Type != "sqlite" {
		t.Fatalf("expected Memory.Storage.Type=\"sqlite\", got %q", cfg.Memory.Storage.Type)
	}
	if !cfg.Memory.Privacy.RedactSecrets || cfg.Memory.Privacy.ExcludeSensitive || cfg.Memory.Privacy.MaxCommandLength != 4096 {
		t.Fatalf("unexpected default Memory.Privacy: %+v", cfg.Memory.Privacy)
	}
	if cfg.Memory.Retention.Enabled || cfg.Memory.Retention.MaxAgeDays != 0 {
		t.Fatalf("unexpected default Memory.Retention: %+v", cfg.Memory.Retention)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, DefaultFileName)

	want := Default()
	want.DebounceSeconds = 10
	want.CommitPrefix = "[ABC] "
	want.Branch = "main"
	want.RetryAttempts = 5

	if err := want.Save(path); err != nil {
		t.Fatalf("Save() failed: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestLoadInheritsDefaultsForOmittedFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, DefaultFileName)

	raw := `{"debounce_seconds": 3, "remote": "upstream"}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatalf("write partial config: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if got.DebounceSeconds != 3 {
		t.Fatalf("expected debounce 3, got %d", got.DebounceSeconds)
	}
	if got.Remote != "upstream" {
		t.Fatalf("expected remote upstream, got %q", got.Remote)
	}
	if len(got.Watch) != 1 || got.Watch[0] != "." {
		t.Fatalf("expected default watch, got %v", got.Watch)
	}
	if got.RetryAttempts != 3 {
		t.Fatalf("expected default retry_attempts 3, got %d", got.RetryAttempts)
	}
	if len(got.SensitivePatterns) == 0 {
		t.Fatal("expected inherited sensitive patterns")
	}
	if !got.AutoCommit || !got.AutoPush {
		t.Fatal("expected inherited AutoCommit/AutoPush true")
	}
	if got.Memory.Enabled {
		t.Fatal("expected legacy config without memory section to keep Memory.Enabled=false")
	}
	if got.Memory.Storage.Type != "sqlite" || !got.Memory.Privacy.RedactSecrets || got.Memory.Privacy.MaxCommandLength != 4096 {
		t.Fatalf("expected inherited Memory defaults for legacy config, got %+v", got.Memory)
	}
}

func TestLoadInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, DefaultFileName)
	if err := os.WriteFile(path, []byte(`{invalid`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestValidateErrors(t *testing.T) {
	absPath := filepath.Join(t.TempDir(), "sub")

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{
			name:    "empty watch",
			mutate:  func(c *Config) { c.Watch = nil },
			wantErr: "watch must contain",
		},
		{
			name:    "blank watch entry",
			mutate:  func(c *Config) { c.Watch = []string{"  "} },
			wantErr: "must not be empty",
		},
		{
			name:    "escaping watch path",
			mutate:  func(c *Config) { c.Watch = []string{"../other"} },
			wantErr: "escape the project root",
		},
		{
			name:    "absolute watch path",
			mutate:  func(c *Config) { c.Watch = []string{absPath} },
			wantErr: "must be relative",
		},
		{
			name:    "debounce zero",
			mutate:  func(c *Config) { c.DebounceSeconds = 0 },
			wantErr: "debounce_seconds",
		},
		{
			name:    "retry negative",
			mutate:  func(c *Config) { c.RetryAttempts = -1 },
			wantErr: "retry_attempts",
		},
		{
			name:    "retry too large",
			mutate:  func(c *Config) { c.RetryAttempts = 11 },
			wantErr: "retry_attempts",
		},
		{
			name:    "empty remote with auto_push",
			mutate:  func(c *Config) { c.AutoPush = true; c.Remote = "" },
			wantErr: "remote must not be empty",
		},
		{
			name:    "whitespace in branch",
			mutate:  func(c *Config) { c.Branch = "feature branch" },
			wantErr: "branch",
		},
		{
			name:    "whitespace in remote",
			mutate:  func(c *Config) { c.Remote = "my remote" },
			wantErr: "remote",
		},
		{
			name:    "max_wait less than debounce",
			mutate:  func(c *Config) { c.DebounceSeconds = 5; c.MaxWaitSeconds = 3 },
			wantErr: "max_wait_seconds",
		},
		{
			name:    "negative min_commit_interval",
			mutate:  func(c *Config) { c.MinCommitIntervalSeconds = -1 },
			wantErr: "min_commit_interval_seconds",
		},
		{
			name:    "invalid webhook scheme",
			mutate:  func(c *Config) { c.Notifications.WebhookURL = "ftp://example.com/hook" },
			wantErr: "notifications.webhook_url",
		},
		{
			name: "invalid ai provider",
			mutate: func(c *Config) {
				c.AI.Enabled = true
				c.AI.Provider = "unknown"
			},
			wantErr: "ai.provider",
		},
		{
			name: "invalid ai endpoint",
			mutate: func(c *Config) {
				c.AI.Enabled = true
				c.AI.Endpoint = "localhost:11434"
			},
			wantErr: "ai.endpoint",
		},
		{
			name: "empty ai model",
			mutate: func(c *Config) {
				c.AI.Enabled = true
				c.AI.Model = ""
			},
			wantErr: "ai.model",
		},
		{
			name: "invalid ai timeout",
			mutate: func(c *Config) {
				c.AI.Enabled = true
				c.AI.TimeoutSeconds = 0
			},
			wantErr: "ai.timeout_seconds",
		},
		{
			name: "checks enabled without commands",
			mutate: func(c *Config) {
				c.Checks.Enabled = true
				c.Checks.Commands = nil
			},
			wantErr: "checks.commands",
		},
		{
			name: "checks invalid timeout",
			mutate: func(c *Config) {
				c.Checks.Enabled = true
				c.Checks.Commands = []string{"go vet ./..."}
				c.Checks.TimeoutSeconds = 0
			},
			wantErr: "checks.timeout_seconds",
		},
		{
			name:    "negative max_file_size_mb",
			mutate:  func(c *Config) { c.MaxFileSizeMB = -1 },
			wantErr: "max_file_size_mb",
		},
		{
			name:    "invalid pull_before_push",
			mutate:  func(c *Config) { c.PullBeforePush = "rebase" },
			wantErr: "pull_before_push",
		},
		{
			name:    "invalid memory storage type",
			mutate:  func(c *Config) { c.Memory.Storage.Type = "postgres" },
			wantErr: "memory.storage.type",
		},
		{
			name:    "negative memory max_command_length",
			mutate:  func(c *Config) { c.Memory.Privacy.MaxCommandLength = -5 },
			wantErr: "memory.privacy.max_command_length",
		},
		{
			name:    "negative memory retention max_age_days",
			mutate:  func(c *Config) { c.Memory.Retention.MaxAgeDays = -1 },
			wantErr: "memory.retention.max_age_days",
		},
		{
			name: "memory retention enabled without max_age_days",
			mutate: func(c *Config) {
				c.Memory.Retention.Enabled = true
				c.Memory.Retention.MaxAgeDays = 0
			},
			wantErr: "memory.retention.max_age_days",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}

func TestValidateAllowsEmptyRemoteWhenAutoPushDisabled(t *testing.T) {
	cfg := Default()
	cfg.AutoPush = false
	cfg.Remote = ""
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid config when auto_push is false, got %v", err)
	}
}

func TestSetValueValidAndInvalid(t *testing.T) {
	cfg := Default()
	if err := SetValue(&cfg, "debounce_seconds", "10"); err != nil {
		t.Fatalf("SetValue debounce_seconds failed: %v", err)
	}
	if cfg.DebounceSeconds != 10 {
		t.Fatalf("expected 10, got %d", cfg.DebounceSeconds)
	}
	if err := SetValue(&cfg, "protected_branches", "main, release/*"); err != nil {
		t.Fatalf("SetValue protected_branches failed: %v", err)
	}
	if !reflect.DeepEqual(cfg.ProtectedBranches, []string{"main", "release/*"}) {
		t.Fatalf("unexpected protected_branches: %v", cfg.ProtectedBranches)
	}
	if err := SetValue(&cfg, "auto_push", "false"); err != nil {
		t.Fatalf("SetValue auto_push failed: %v", err)
	}
	if cfg.AutoPush {
		t.Fatal("expected AutoPush false")
	}

	// Invalid value must not mutate cfg.
	if err := SetValue(&cfg, "debounce_seconds", "0"); err == nil {
		t.Fatal("expected error for debounce_seconds=0")
	}
	if cfg.DebounceSeconds != 10 {
		t.Fatalf("invalid SetValue mutated cfg: %d", cfg.DebounceSeconds)
	}
	if err := SetValue(&cfg, "unknown_key", "x"); err == nil {
		t.Fatal("expected error for unknown key")
	}

	if err := SetValue(&cfg, "memory.enabled", "true"); err != nil {
		t.Fatalf("SetValue memory.enabled failed: %v", err)
	}
	if !cfg.Memory.Enabled {
		t.Fatal("expected Memory.Enabled true")
	}
	if err := SetValue(&cfg, "memory.capture.powershell", "true"); err != nil {
		t.Fatalf("SetValue memory.capture.powershell failed: %v", err)
	}
	if !cfg.Memory.Capture.PowerShell {
		t.Fatal("expected Memory.Capture.PowerShell true")
	}
	if err := SetValue(&cfg, "memory.storage.path", "C:/tmp/mem.db"); err != nil {
		t.Fatalf("SetValue memory.storage.path failed: %v", err)
	}
	if cfg.Memory.Storage.Path != "C:/tmp/mem.db" {
		t.Fatalf("unexpected Memory.Storage.Path: %q", cfg.Memory.Storage.Path)
	}
	if err := SetValue(&cfg, "memory.privacy.redact_secrets", "false"); err != nil {
		t.Fatalf("SetValue memory.privacy.redact_secrets failed: %v", err)
	}
	if cfg.Memory.Privacy.RedactSecrets {
		t.Fatal("expected Memory.Privacy.RedactSecrets false")
	}
	if err := SetValue(&cfg, "memory.privacy.exclude_sensitive", "true"); err != nil {
		t.Fatalf("SetValue memory.privacy.exclude_sensitive failed: %v", err)
	}
	if !cfg.Memory.Privacy.ExcludeSensitive {
		t.Fatal("expected Memory.Privacy.ExcludeSensitive true")
	}
	if err := SetValue(&cfg, "memory.privacy.max_command_length", "2048"); err != nil {
		t.Fatalf("SetValue memory.privacy.max_command_length failed: %v", err)
	}
	if cfg.Memory.Privacy.MaxCommandLength != 2048 {
		t.Fatalf("expected 2048, got %d", cfg.Memory.Privacy.MaxCommandLength)
	}
	if err := SetValue(&cfg, "memory.privacy.exclude_patterns", "secret*, token*"); err != nil {
		t.Fatalf("SetValue memory.privacy.exclude_patterns failed: %v", err)
	}
	if !reflect.DeepEqual(cfg.Memory.Privacy.ExcludePatterns, []string{"secret*", "token*"}) {
		t.Fatalf("unexpected ExcludePatterns: %v", cfg.Memory.Privacy.ExcludePatterns)
	}
	if err := SetValue(&cfg, "memory.retention.enabled", "true"); err == nil {
		t.Fatal("expected error enabling retention with max_age_days=0")
	}
	if cfg.Memory.Retention.Enabled {
		t.Fatal("invalid memory.retention.enabled mutated cfg")
	}
	if err := SetValue(&cfg, "memory.retention.max_age_days", "30"); err != nil {
		t.Fatalf("SetValue memory.retention.max_age_days failed: %v", err)
	}
	if err := SetValue(&cfg, "memory.retention.enabled", "true"); err != nil {
		t.Fatalf("SetValue memory.retention.enabled failed: %v", err)
	}
	if err := SetValue(&cfg, "memory.storage.type", "mysql"); err == nil {
		t.Fatal("expected error for unsupported memory.storage.type")
	}
	if cfg.Memory.Storage.Type != "sqlite" {
		t.Fatalf("invalid memory.storage.type mutated cfg: %q", cfg.Memory.Storage.Type)
	}
}

func TestApplyPreset(t *testing.T) {
	for _, name := range PresetNames() {
		cfg := Default()
		if err := ApplyPreset(&cfg, name); err != nil {
			t.Fatalf("ApplyPreset(%q) failed: %v", name, err)
		}
		if len(cfg.ProtectedBranches) == 0 {
			t.Fatalf("preset %q should set protected_branches", name)
		}
	}
	cfg := Default()
	if err := ApplyPreset(&cfg, "go"); err != nil {
		t.Fatal(err)
	}
	if !cfg.Checks.Enabled || len(cfg.Checks.Commands) == 0 {
		t.Fatalf("go preset should enable checks, got %+v", cfg.Checks)
	}
	if err := ApplyPreset(&cfg, "nonexistent"); err == nil {
		t.Fatal("expected error for unknown preset")
	}
}
