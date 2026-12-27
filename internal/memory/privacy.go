package memory

import (
	"path"
	"regexp"
	"strings"
)

// PrivacyOptions controls secret detection, redaction, exclusion, and length limits.
// Note: regex-based redaction is defense-in-depth, not a complete security guarantee.
// Users handling highly sensitive credentials should enable ExcludeSensitive or pause capture.
type PrivacyOptions struct {
	RedactSecrets    bool
	ExcludeSensitive bool
	ExcludePatterns  []string
	MaxCommandLength int
}

// SanitizeResult summarizes how SanitizeCommand transformed or filtered a command.
type SanitizeResult struct {
	Command   string
	Excluded  bool
	Redacted  bool
	Truncated bool
	Reason    string
}

var (
	// Matches env/shell assignments such as TOKEN=abc, $env:OPENAI_API_KEY = "sk-...", export AWS_SECRET_ACCESS_KEY='...'
	reEnvAssignment = regexp.MustCompile(`(?i)(\b(?:export\s+|set\s+|\$env:)?[A-Za-z0-9_]*(?:TOKEN|API_KEY|APIKEY|SECRET|PASSWORD|PASSWD|AUTH_KEY|ACCESS_KEY|PRIVATE_KEY|CLIENT_SECRET)[A-Za-z0-9_]*\s*=\s*)(?:"[^"]*"|'[^']*'|[^\s;&|]+)`)
	// Matches CLI flags such as --token abc, --password=abc, --api-key "abc", --secret abc
	reCLIFlagSecret = regexp.MustCompile(`(?i)(--(?:token|password|passwd|api[-_]?key|secret|client[-_]?secret|auth[-_]?token)(?:=|\s+))(?:"[^"]*"|'[^']*'|[^\s;&|]+)`)
	// Matches Authorization: Bearer <token> or Authorization: Basic <token>
	reAuthHeader = regexp.MustCompile(`(?i)(Authorization:\s*(?:Bearer|Basic)\s+)(?:"[^"]*"|'[^']*'|[^\s"';&|]+)`)
	// Matches URL credentials such as https://user:pass@host
	reURLCreds = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^\s:/@]+:)([^\s/@]+)(@)`)
	// Matches well-known secret token prefixes
	reKnownToken = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|sk-[A-Za-z0-9_-]{16,}|xox[baprs]-[A-Za-z0-9-]{10,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})\b`)
	// Matches PEM private key headers
	rePrivateKey = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
)

// SanitizeCommand checks user exclusion patterns, detects/redacts (or drops)
// sensitive values, and enforces MaxCommandLength.
func SanitizeCommand(raw string, opts PrivacyOptions) SanitizeResult {
	cmd := strings.TrimSpace(raw)
	if cmd == "" {
		return SanitizeResult{}
	}

	// 1. Check explicit exclusion patterns first (regex via "re:", glob, or substring).
	for _, pat := range opts.ExcludePatterns {
		p := strings.TrimSpace(pat)
		if p == "" {
			continue
		}
		if matchesExcludePattern(cmd, p) {
			return SanitizeResult{
				Excluded: true,
				Reason:   "excluded_pattern",
			}
		}
	}

	// 2. Detect high-confidence secret patterns.
	res := SanitizeResult{Command: cmd}
	detected := false

	applyReplace := func(re *regexp.Regexp, repl string) {
		if re.MatchString(res.Command) {
			detected = true
			if opts.RedactSecrets && !opts.ExcludeSensitive {
				res.Command = re.ReplaceAllString(res.Command, repl)
				res.Redacted = true
			}
		}
	}

	if rePrivateKey.MatchString(res.Command) {
		detected = true
		if opts.RedactSecrets && !opts.ExcludeSensitive {
			res.Command = rePrivateKey.ReplaceAllString(res.Command, "[REDACTED_PRIVATE_KEY]")
			res.Redacted = true
		}
	}
	applyReplace(reURLCreds, "${1}[REDACTED]${3}")
	applyReplace(reAuthHeader, "${1}[REDACTED]")
	applyReplace(reEnvAssignment, "${1}[REDACTED]")
	applyReplace(reCLIFlagSecret, "${1}[REDACTED]")
	applyReplace(reKnownToken, "[REDACTED]")

	if detected && opts.ExcludeSensitive {
		return SanitizeResult{
			Excluded: true,
			Reason:   "sensitive_command",
		}
	}

	// 3. Enforce max command length after redaction so secrets aren't partially left behind.
	if opts.MaxCommandLength > 0 {
		runes := []rune(res.Command)
		if len(runes) > opts.MaxCommandLength {
			res.Command = string(runes[:opts.MaxCommandLength])
			res.Truncated = true
		}
	}

	return res
}

func matchesExcludePattern(cmd, pattern string) bool {
	if strings.HasPrefix(pattern, "re:") {
		expr := strings.TrimPrefix(pattern, "re:")
		if re, err := regexp.Compile(expr); err == nil {
			return re.MatchString(cmd)
		}
		return false
	}
	lowerCmd := strings.ToLower(cmd)
	lowerPat := strings.ToLower(pattern)
	if strings.ContainsAny(lowerPat, "*?[") {
		if matched, err := path.Match(lowerPat, lowerCmd); err == nil && matched {
			return true
		}
		// Also match glob against individual tokens so e.g. "secret*" catches "echo secret_val".
		for _, tok := range strings.Fields(lowerCmd) {
			if matched, err := path.Match(lowerPat, tok); err == nil && matched {
				return true
			}
		}
		return false
	}
	return strings.Contains(lowerCmd, lowerPat)
}
