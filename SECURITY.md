# Security Policy

## Local-First & Privacy Model

AutoGit (`autogit-cli`) and its optional RepoMemory subsystem are designed as local-only developer tools:

- **No telemetry or cloud sync:** Neither AutoGit Core nor RepoMemory sends telemetry, analytics, or command history to external servers.
- **No credential storage:** Git credentials and optional AI API keys are never stored in `.autogit.json` (AI keys are read only from environment variables).
- **No source/diff exfiltration:** Optional AI commit message generation sends only sanitized file path, status, and line-count metadata — never raw file contents or code diffs.
- **Secret protection:**
  - AutoGit Core skips `.env`, private keys (`*.pem`, `*.key`, `id_rsa`, `id_ed25519`), credentials files, and oversized files (`max_file_size_mb`).
  - RepoMemory redacts common secret patterns (`memory.privacy.redact_secrets: true`) or drops sensitive commands completely (`memory.privacy.exclude_sensitive: true`), and supports `autogit memory pause` and `autogit memory privacy-test`.

## Reporting a Vulnerability

If you discover a security issue (such as unintended secret staging, destructive Git command execution, or command-history leakage):

1. **Do not** open a public issue with exploit details.
2. Report it privately via GitHub Security Advisories on `JosephJonathanFernandes/autogit-cli` or email the maintainer directly.
3. Include reproduction steps, affected version (`autogit version`), and OS/shell details.
