package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"autogit/internal/config"
)

// AIGenerator sends ONLY sanitized diff metadata (file paths, statuses, line counts —
// never raw file contents or secrets) to an opt-in Ollama or OpenAI-compatible endpoint.
type AIGenerator struct {
	Provider  string
	Endpoint  string
	Model     string
	APIKeyEnv string
	Timeout   time.Duration
	Client    *http.Client
}

// FallbackGenerator tries Primary and falls back to Secondary if Primary fails.
type FallbackGenerator struct {
	Primary    Generator
	Secondary  Generator
	OnFallback func(error)
}

// Generate invokes Primary, falling back to Secondary on any error.
func (f *FallbackGenerator) Generate(ctx context.Context, summary DiffSummary) (string, error) {
	if f.Primary != nil {
		msg, err := f.Primary.Generate(ctx, summary)
		if err == nil && strings.TrimSpace(msg) != "" {
			return msg, nil
		}
		if f.OnFallback != nil && err != nil {
			f.OnFallback(err)
		}
	}
	if f.Secondary == nil {
		return "", errors.New("no fallback commit message generator configured")
	}
	return f.Secondary.Generate(ctx, summary)
}

// NewGeneratorFromConfig constructs a Generator matching cfg.
// When AI is disabled, it returns a deterministic Conventional Commits generator.
// When AI is enabled, it wraps AIGenerator in a FallbackGenerator backed by the deterministic generator.
func NewGeneratorFromConfig(cfg config.Config, onFallback func(error)) Generator {
	det := NewDeterministicGeneratorWithTemplate(cfg.CommitTemplate)
	if !cfg.AI.Enabled {
		return det
	}
	timeout := time.Duration(cfg.AI.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ai := &AIGenerator{
		Provider:  strings.ToLower(strings.TrimSpace(cfg.AI.Provider)),
		Endpoint:  strings.TrimSpace(cfg.AI.Endpoint),
		Model:     strings.TrimSpace(cfg.AI.Model),
		APIKeyEnv: strings.TrimSpace(cfg.AI.APIKeyEnv),
		Timeout:   timeout,
	}
	return &FallbackGenerator{
		Primary:    ai,
		Secondary:  det,
		OnFallback: onFallback,
	}
}

// Generate calls the configured AI provider with sanitized diff metadata.
func (a *AIGenerator) Generate(ctx context.Context, summary DiffSummary) (string, error) {
	if len(summary.Files) == 0 {
		return "", errors.New("cannot generate commit message: no changed files")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	prompt := buildMetadataPrompt(summary)
	var payload []byte
	var err error

	provider := strings.ToLower(strings.TrimSpace(a.Provider))
	switch provider {
	case "ollama":
		payload, err = json.Marshal(map[string]any{
			"model":  a.Model,
			"prompt": prompt,
			"stream": false,
		})
	case "openai_compatible":
		payload, err = json.Marshal(map[string]any{
			"model": a.Model,
			"messages": []map[string]string{
				{
					"role":    "system",
					"content": "Write a single concise Conventional Commit subject line (<= 72 chars). Output only the commit message with no quotes or markdown.",
				},
				{
					"role":    "user",
					"content": prompt,
				},
			},
			"temperature": 0.2,
		})
	default:
		return "", fmt.Errorf("unsupported AI provider %q", a.Provider)
	}
	if err != nil {
		return "", fmt.Errorf("marshal AI request: %w", err)
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, a.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("build AI request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if a.APIKeyEnv != "" {
		if token := strings.TrimSpace(os.Getenv(a.APIKeyEnv)); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}

	client := a.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("AI request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read AI response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("AI endpoint returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	rawMsg, err := parseAIResponse(provider, body)
	if err != nil {
		return "", err
	}
	cleaned := sanitizeAIMessage(rawMsg, summary.Prefix)
	if cleaned == "" {
		return "", errors.New("AI returned an empty or generic commit message")
	}
	return cleaned, nil
}

func buildMetadataPrompt(summary DiffSummary) string {
	var b strings.Builder
	b.WriteString("Generate a single Conventional Commit subject line (max 72 chars) for these file metadata changes.\n")
	b.WriteString("Do not include quotes, backticks, or explanations. Avoid generic phrases like 'auto commit'.\n")
	b.WriteString("Changed files:\n")
	for _, f := range summary.Files {
		fmt.Fprintf(&b, "- [%s] %s (+%d/-%d)\n", statusCode(f.Status), f.Path, f.Insertions, f.Deletions)
	}
	return b.String()
}

func parseAIResponse(provider string, body []byte) (string, error) {
	switch provider {
	case "ollama":
		var out struct {
			Response string `json:"response"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return "", fmt.Errorf("parse ollama response: %w", err)
		}
		return out.Response, nil
	case "openai_compatible":
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return "", fmt.Errorf("parse openai_compatible response: %w", err)
		}
		if len(out.Choices) == 0 {
			return "", errors.New("openai_compatible response contained no choices")
		}
		return out.Choices[0].Message.Content, nil
	default:
		return "", fmt.Errorf("unsupported AI provider %q", provider)
	}
}

func sanitizeAIMessage(raw, prefix string) string {
	line := ""
	for _, l := range strings.Split(raw, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			line = l
			break
		}
	}
	line = strings.Trim(line, "`\"' ")
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	if strings.Contains(strings.ToLower(line), "auto commit") {
		return ""
	}
	if prefix != "" && !strings.HasPrefix(line, prefix) {
		line = prefix + line
	}
	return truncateRunes(line, maxSubjectLen)
}
