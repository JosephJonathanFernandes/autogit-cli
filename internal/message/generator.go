package message

import (
	"context"
	"fmt"
	"path"
	"strings"
)

const maxSubjectLen = 72

// ChangedFile summarizes a single staged file change.
type ChangedFile struct {
	Path       string
	OrigPath   string
	Status     string // "A", "M", "D", "R", "C", "T", etc.
	Insertions int
	Deletions  int
}

// DiffSummary holds the metadata inspected to generate a commit message.
type DiffSummary struct {
	Files  []ChangedFile
	Prefix string
}

// Generator produces a commit message from a DiffSummary.
// Keeping this as an interface lets AI-based generators plug in later.
type Generator interface {
	Generate(ctx context.Context, summary DiffSummary) (string, error)
}

// DeterministicGenerator generates Conventional Commit messages locally
// from file paths, statuses, and diff line counts. It never calls external APIs.
type DeterministicGenerator struct {
	Template string
}

// NewDeterministicGenerator returns a new local Conventional Commits generator.
func NewDeterministicGenerator() *DeterministicGenerator {
	return &DeterministicGenerator{}
}

// NewDeterministicGeneratorWithTemplate returns a deterministic generator formatted with tpl.
// Supported placeholders: {prefix}, {type}, {scope}, {scope_parens}, {subject}, {files_count}.
func NewDeterministicGeneratorWithTemplate(tpl string) *DeterministicGenerator {
	return &DeterministicGenerator{Template: tpl}
}

// Generate creates a concise Conventional Commit message describing summary.
func (g *DeterministicGenerator) Generate(_ context.Context, summary DiffSummary) (string, error) {
	if len(summary.Files) == 0 {
		return "", fmt.Errorf("cannot generate commit message: no changed files")
	}

	commitType := classifyType(summary.Files)
	scope := detectScope(summary.Files)
	subject := buildSubject(commitType, summary.Files)

	var header string
	if strings.TrimSpace(g.Template) != "" {
		scopeParens := ""
		if scope != "" {
			scopeParens = "(" + scope + ")"
		}
		replacer := strings.NewReplacer(
			"{prefix}", summary.Prefix,
			"{type}", commitType,
			"{scope}", scope,
			"{scope_parens}", scopeParens,
			"{subject}", subject,
			"{files_count}", fmt.Sprintf("%d", len(summary.Files)),
		)
		header = strings.TrimSpace(replacer.Replace(g.Template))
	} else {
		header = commitType
		if scope != "" {
			header += "(" + scope + ")"
		}
		header += ": " + subject
		if summary.Prefix != "" {
			header = summary.Prefix + header
		}
	}

	header = truncateRunes(header, maxSubjectLen)
	return header, nil
}

func classifyType(files []ChangedFile) string {
	counts := map[string]int{}
	allAdded := true
	allDeleted := true
	allRenamed := true

	for _, f := range files {
		s := statusCode(f.Status)
		if s != "A" {
			allAdded = false
		}
		if s != "D" {
			allDeleted = false
		}
		if s != "R" {
			allRenamed = false
		}
		counts[classifyFile(f.Path)]++
	}

	total := len(files)
	if counts["docs"] == total {
		return "docs"
	}
	if counts["test"] == total {
		return "test"
	}
	if counts["ci"] == total {
		return "ci"
	}
	if counts["style"] == total {
		return "style"
	}
	if counts["build"] == total {
		return "build"
	}
	if counts["chore"] == total {
		return "chore"
	}
	if allRenamed && counts["code"] > 0 {
		return "refactor"
	}
	if allAdded && counts["code"] > 0 {
		return "feat"
	}
	if allDeleted {
		return "chore"
	}

	// Heuristic for bug fixes: small modification or fix-related filename.
	if counts["code"] > 0 {
		if hasFixHint(files) {
			return "fix"
		}
		if totalInsertions(files) == 0 && totalDeletions(files) > 0 {
			return "refactor"
		}
		if anyAdded(files) {
			return "feat"
		}
		// Balanced rewrites often indicate refactoring.
		ins, del := totalInsertions(files), totalDeletions(files)
		if ins > 0 && del > 0 && ins+del >= 20 && absDiff(ins, del) <= max(4, (ins+del)/5) {
			return "refactor"
		}
		return "fix"
	}

	// Mixed non-code files: pick dominant category.
	best := "chore"
	bestCount := 0
	for _, cat := range []string{"docs", "test", "ci", "build", "style", "chore"} {
		if counts[cat] > bestCount {
			best = cat
			bestCount = counts[cat]
		}
	}
	return best
}

func classifyFile(p string) string {
	norm := strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	base := path.Base(norm)
	ext := path.Ext(base)

	if strings.HasPrefix(norm, ".github/") || strings.HasPrefix(norm, ".gitlab-ci") ||
		base == "jenkinsfile" || base == ".travis.yml" || strings.HasPrefix(norm, ".circleci/") {
		return "ci"
	}

	if isTestFile(norm, base) {
		return "test"
	}

	if isDocFile(norm, base, ext) {
		return "docs"
	}

	if isBuildFile(base, ext) {
		return "build"
	}

	if isStyleFile(ext) {
		return "style"
	}

	if isConfigOrChoreFile(base, ext) {
		return "chore"
	}

	return "code"
}

func isTestFile(norm, base string) bool {
	if strings.HasSuffix(base, "_test.go") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasPrefix(base, "test_") ||
		strings.HasSuffix(base, "_test.py") {
		return true
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "test" || seg == "tests" || seg == "__tests__" {
			return true
		}
	}
	return false
}

func isDocFile(norm, base, ext string) bool {
	if ext == ".md" || ext == ".rst" || ext == ".adoc" || ext == ".txt" {
		return true
	}
	switch base {
	case "license", "license.md", "notice", "authors", "changelog":
		return true
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "docs" || seg == "doc" {
			return true
		}
	}
	return false
}

func isBuildFile(base, ext string) bool {
	switch base {
	case "makefile", "dockerfile", "docker-compose.yml", "docker-compose.yaml",
		"go.mod", "go.sum", "package.json", "package-lock.json", "pnpm-lock.yaml",
		"cargo.toml", "cargo.lock", "pyproject.toml", "requirements.txt", "cmakelists.txt":
		return true
	}
	return ext == ".mk" || ext == ".gradle"
}

func isStyleFile(ext string) bool {
	switch ext {
	case ".css", ".scss", ".sass", ".less":
		return true
	}
	return false
}

func isConfigOrChoreFile(base, ext string) bool {
	if strings.HasPrefix(base, ".git") || base == ".editorconfig" || base == ".prettierrc" ||
		base == ".eslintrc" || base == ".autogit.json" || base == ".autogit.example.json" {
		return true
	}
	switch ext {
	case ".json", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".env", ".lock":
		return true
	}
	return false
}

func detectScope(files []ChangedFile) string {
	commonDir := ""
	for i, f := range files {
		norm := strings.ReplaceAll(f.Path, "\\", "/")
		dir := path.Dir(norm)
		if dir == "." || dir == "/" || dir == "" {
			return ""
		}
		parts := strings.Split(dir, "/")
		candidate := parts[0]
		if candidate == "internal" || candidate == "pkg" || candidate == "cmd" || candidate == "src" {
			if len(parts) > 1 {
				candidate = parts[1]
			} else {
				return ""
			}
		}
		if i == 0 {
			commonDir = candidate
		} else if candidate != commonDir {
			return ""
		}
	}
	commonDir = strings.ToLower(strings.TrimSpace(commonDir))
	if commonDir == "" || len(commonDir) > 18 || strings.ContainsAny(commonDir, " ()") {
		return ""
	}
	return commonDir
}

func buildSubject(commitType string, files []ChangedFile) string {
	if len(files) == 1 {
		f := files[0]
		name := friendlyFileName(f.Path)
		switch statusCode(f.Status) {
		case "A":
			return "add " + name
		case "D":
			return "remove " + name
		case "R":
			if f.OrigPath != "" {
				return "rename " + friendlyFileName(f.OrigPath) + " to " + name
			}
			return "rename " + name
		default:
			if commitType == "fix" {
				return "fix " + name
			}
			if commitType == "refactor" {
				return "refactor " + name
			}
			return "update " + name
		}
	}

	verb := "update"
	if allHaveStatus(files, "A") {
		verb = "add"
	} else if allHaveStatus(files, "D") {
		verb = "remove"
	} else if allHaveStatus(files, "R") {
		verb = "reorganize"
	} else if commitType == "refactor" {
		verb = "refactor"
	} else if commitType == "fix" {
		verb = "fix"
	}

	first := friendlyFileName(files[0].Path)
	second := friendlyFileName(files[1].Path)
	if len(files) == 2 {
		return fmt.Sprintf("%s %s and %s", verb, first, second)
	}
	return fmt.Sprintf("%s %s and %d other files", verb, first, len(files)-1)
}

func friendlyFileName(p string) string {
	norm := strings.ReplaceAll(p, "\\", "/")
	return path.Base(norm)
}

func statusCode(s string) string {
	if s == "" {
		return "M"
	}
	return strings.ToUpper(s[:1])
}

func allHaveStatus(files []ChangedFile, want string) bool {
	for _, f := range files {
		if statusCode(f.Status) != want {
			return false
		}
	}
	return true
}

func anyAdded(files []ChangedFile) bool {
	for _, f := range files {
		if statusCode(f.Status) == "A" {
			return true
		}
	}
	return false
}

func hasFixHint(files []ChangedFile) bool {
	for _, f := range files {
		lower := strings.ToLower(f.Path)
		if strings.Contains(lower, "fix") || strings.Contains(lower, "bug") || strings.Contains(lower, "patch") {
			return true
		}
	}
	return false
}

func totalInsertions(files []ChangedFile) int {
	n := 0
	for _, f := range files {
		n += f.Insertions
	}
	return n
}

func totalDeletions(files []ChangedFile) int {
	n := 0
	for _, f := range files {
		n += f.Deletions
	}
	return n
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return string(r[:maxLen])
	}
	return string(r[:maxLen-3]) + "..."
}
