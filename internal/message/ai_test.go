package message

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"autogit/internal/config"
)

func TestDeterministicTemplateFormatting(t *testing.T) {
	gen := NewDeterministicGeneratorWithTemplate("{prefix}[{type}{scope_parens}] {subject} ({files_count} file)")
	got, err := gen.Generate(context.Background(), DiffSummary{
		Prefix: "BOT: ",
		Files:  []ChangedFile{{Path: "internal/auth/token.go", Status: "A", Insertions: 20}},
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	want := "BOT: [feat(auth)] add token.go (1 file)"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAIGeneratorOllama(t *testing.T) {
	var receivedPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		receivedPrompt, _ = req["prompt"].(string)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"response": "`feat(auth): add token validation`\nextra ignored line",
		})
	}))
	defer srv.Close()

	ai := &AIGenerator{
		Provider: "ollama",
		Endpoint: srv.URL,
		Model:    "llama3.2",
		Timeout:  5 * time.Second,
	}
	got, err := ai.Generate(context.Background(), DiffSummary{
		Files: []ChangedFile{{Path: "internal/auth/token.go", Status: "A", Insertions: 30}},
	})
	if err != nil {
		t.Fatalf("ollama Generate failed: %v", err)
	}
	if got != "feat(auth): add token validation" {
		t.Fatalf("unexpected sanitized message: %q", got)
	}
	if !strings.Contains(receivedPrompt, "internal/auth/token.go") {
		t.Fatalf("expected filename metadata in prompt, got %q", receivedPrompt)
	}
}

func TestAIGeneratorOpenAICompatibleWithEnvKey(t *testing.T) {
	t.Setenv("TEST_AUTOGIT_AI_KEY", "sk-test-token")

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": "\"docs: update installation guide\""}},
			},
		})
	}))
	defer srv.Close()

	ai := &AIGenerator{
		Provider:  "openai_compatible",
		Endpoint:  srv.URL,
		Model:     "gpt-4o-mini",
		APIKeyEnv: "TEST_AUTOGIT_AI_KEY",
		Timeout:   5 * time.Second,
	}
	got, err := ai.Generate(context.Background(), DiffSummary{
		Prefix: "[DOC] ",
		Files:  []ChangedFile{{Path: "README.md", Status: "M", Insertions: 5}},
	})
	if err != nil {
		t.Fatalf("openai_compatible Generate failed: %v", err)
	}
	if gotAuth != "Bearer sk-test-token" {
		t.Fatalf("expected Bearer header from env var, got %q", gotAuth)
	}
	if got != "[DOC] docs: update installation guide" {
		t.Fatalf("unexpected message: %q", got)
	}
}

func TestFallbackGeneratorFallsBackOnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("server error"))
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.AI = config.AIConfig{
		Enabled:        true,
		Provider:       "ollama",
		Endpoint:       srv.URL,
		Model:          "llama3.2",
		TimeoutSeconds: 5,
	}

	var fallbackErr error
	gen := NewGeneratorFromConfig(cfg, func(err error) { fallbackErr = err })
	got, err := gen.Generate(context.Background(), DiffSummary{
		Files: []ChangedFile{{Path: "README.md", Status: "M", Insertions: 2}},
	})
	if err != nil {
		t.Fatalf("expected fallback to succeed, got %v", err)
	}
	if fallbackErr == nil {
		t.Fatal("expected fallback callback to be invoked on HTTP 500")
	}
	if got != "docs: update README.md" {
		t.Fatalf("expected deterministic fallback message, got %q", got)
	}
}
