package message

import (
	"context"
	"strings"
	"testing"
)

func TestDeterministicGenerator(t *testing.T) {
	gen := NewDeterministicGenerator()
	ctx := context.Background()

	tests := []struct {
		name     string
		summary  DiffSummary
		want     string
		wantPref string
	}{
		{
			name: "docs update",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: "README.md", Status: "M", Insertions: 10, Deletions: 2}},
			},
			want: "docs: update README.md",
		},
		{
			name: "single new code file in internal package",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: "internal/auth/login.go", Status: "A", Insertions: 40}},
			},
			want: "feat(auth): add login.go",
		},
		{
			name: "test file added",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: "internal/auth/login_test.go", Status: "A", Insertions: 25}},
			},
			want: "test(auth): add login_test.go",
		},
		{
			name: "small bug fix",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: "internal/login/validator.go", Status: "M", Insertions: 3, Deletions: 2}},
			},
			want: "fix(login): fix validator.go",
		},
		{
			name: "refactor balanced rewrite",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: "internal/db/utils.go", Status: "M", Insertions: 25, Deletions: 24}},
			},
			want: "refactor(db): refactor utils.go",
		},
		{
			name: "rename code file",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: "internal/db/pool.go", OrigPath: "internal/db/conn.go", Status: "R"}},
			},
			want: "refactor(db): rename conn.go to pool.go",
		},
		{
			name: "config chore update",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: ".autogit.json", Status: "M", Insertions: 1, Deletions: 1}},
			},
			want: "chore: update .autogit.json",
		},
		{
			name: "delete file",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: "old/helper.go", Status: "D", Deletions: 30}},
			},
			want: "chore(old): remove helper.go",
		},
		{
			name: "ci workflow",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: ".github/workflows/ci.yml", Status: "A", Insertions: 30}},
			},
			want: "ci(.github): add ci.yml",
		},
		{
			name: "build file",
			summary: DiffSummary{
				Files: []ChangedFile{{Path: "go.mod", Status: "M", Insertions: 2}},
			},
			want: "build: update go.mod",
		},
		{
			name: "two files",
			summary: DiffSummary{
				Files: []ChangedFile{
					{Path: "internal/api/a.go", Status: "A", Insertions: 10},
					{Path: "internal/api/b.go", Status: "A", Insertions: 10},
				},
			},
			want: "feat(api): add a.go and b.go",
		},
		{
			name: "many files with prefix",
			summary: DiffSummary{
				Prefix: "[PROJ-42] ",
				Files: []ChangedFile{
					{Path: "a.go", Status: "M", Insertions: 5, Deletions: 1},
					{Path: "b.go", Status: "M", Insertions: 3, Deletions: 1},
					{Path: "c.go", Status: "M", Insertions: 2, Deletions: 1},
				},
			},
			want: "[PROJ-42] fix: fix a.go and 2 other files",
		},
		{
			name: "very long filename truncated to 72 chars",
			summary: DiffSummary{
				Files: []ChangedFile{
					{Path: "internal/verylongpackagename/extremely_long_filename_that_exceeds_conventional_commit_subject_limit.go", Status: "A"},
				},
			},
			wantPref: "feat: add extremely_long_filename_",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := gen.Generate(ctx, tc.summary)
			if err != nil {
				t.Fatalf("Generate() error: %v", err)
			}
			if len([]rune(got)) > maxSubjectLen {
				t.Fatalf("message exceeds %d chars: %q (%d)", maxSubjectLen, got, len([]rune(got)))
			}
			if strings.Contains(strings.ToLower(got), "auto commit") {
				t.Fatalf("message must not be generic 'auto commit': %q", got)
			}
			if tc.want != "" && got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.wantPref != "" && !strings.HasPrefix(got, tc.wantPref) {
				t.Fatalf("got %q, want prefix %q", got, tc.wantPref)
			}
		})
	}
}

func TestDeterministicGeneratorEmptyFails(t *testing.T) {
	gen := NewDeterministicGenerator()
	if _, err := gen.Generate(context.Background(), DiffSummary{}); err == nil {
		t.Fatal("expected error for empty diff summary")
	}
}
