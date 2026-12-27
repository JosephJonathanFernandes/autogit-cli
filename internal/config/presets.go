package config

import (
	"fmt"
	"strings"
)

// PresetNames returns the supported `autogit init --preset` names.
func PresetNames() []string {
	return []string{"go", "node", "python", "strict"}
}

// ApplyPreset applies opinionated safe defaults for the named project preset.
func ApplyPreset(cfg *Config, name string) error {
	if cfg == nil {
		return fmt.Errorf("config must not be nil")
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "go":
		cfg.Ignore = appendUnique(cfg.Ignore, "bin", "coverage.out")
		cfg.ProtectedBranches = appendUnique(cfg.ProtectedBranches, "main")
		cfg.Checks = ChecksConfig{
			Enabled:        true,
			Commands:       []string{"go vet ./..."},
			TimeoutSeconds: 60,
		}
	case "node":
		cfg.Ignore = appendUnique(cfg.Ignore, ".next", ".nuxt", "coverage", ".cache")
		cfg.ProtectedBranches = appendUnique(cfg.ProtectedBranches, "main")
	case "python":
		cfg.Ignore = appendUnique(cfg.Ignore, ".pytest_cache", ".mypy_cache", "*.pyc", ".eggs")
		cfg.ProtectedBranches = appendUnique(cfg.ProtectedBranches, "main")
	case "strict":
		cfg.RequireConfirmation = true
		cfg.ProtectedBranches = appendUnique(cfg.ProtectedBranches, "main", "master", "release/*")
		if cfg.MaxWaitSeconds == 0 {
			cfg.MaxWaitSeconds = 60
		}
	default:
		return fmt.Errorf("unknown preset %q (available: %s)", name, strings.Join(PresetNames(), ", "))
	}
	return cfg.Validate()
}

func appendUnique(base []string, extra ...string) []string {
	seen := make(map[string]struct{}, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range base {
		k := strings.ToLower(strings.TrimSpace(s))
		if k == "" {
			continue
		}
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range extra {
		k := strings.ToLower(strings.TrimSpace(s))
		if k == "" {
			continue
		}
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
