package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Task routes a request to a model. The router maps Task to a provider+model.
type Task string

const (
	TaskClassifyReply Task = "classify_reply"
	TaskExtract       Task = "extract"
	TaskDraftMessage  Task = "draft_message"
	TaskNegotiate     Task = "negotiate"
	TaskLegalSuggest  Task = "legal_suggest"
	TaskSummarizeCase Task = "summarize_case"
)

type Message struct {
	Role    string `json:"role"` // system | user | assistant
	Content string `json:"content"`
}

type Request struct {
	Task        Task            `json:"task"`
	System      string          `json:"system,omitempty"`
	Messages    []Message       `json:"messages"`
	Schema      json.RawMessage `json:"schema,omitempty"` // JSON schema for structured output
	MaxTokens   int             `json:"max_tokens,omitempty"`
	Temperature float64         `json:"temperature,omitempty"`
}

type Response struct {
	Text         string          `json:"text"`
	JSON         json.RawMessage `json:"json,omitempty"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	InputTokens  int             `json:"input_tokens"`
	OutputTokens int             `json:"output_tokens"`
	CostMicro    int64           `json:"cost_micro"`
	LatencyMS    int64           `json:"latency_ms"`
}

// Gateway is one model provider.
type Gateway interface {
	Name() string
	// Ready performs a live readiness probe (models list + structured-output ping).
	Ready(ctx context.Context) error
	Complete(ctx context.Context, req Request) (Response, error)
}

// Config describes one org provider. Kind is one of: openai, anthropic, openai_compat, codex_oauth, claude_oauth.
type Config struct {
	Kind         string `json:"kind"`
	BaseURL      string `json:"base_url"`
	Model        string `json:"model"`
	APIKey       string `json:"api_key,omitempty"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	AccountID    string `json:"account_id,omitempty"`
}

// New builds a Gateway for cfg. Unknown kinds are rejected.
func New(cfg Config) (Gateway, error) {
	kind := strings.ToLower(strings.TrimSpace(cfg.Kind))
	switch kind {
	case KindOpenAI, KindAnthropic, KindOpenAICompat, KindCodexOAuth, KindClaudeOAuth:
	default:
		return nil, fmt.Errorf("providers: unknown provider kind %q", cfg.Kind)
	}

	baseRaw := strings.TrimSpace(cfg.BaseURL)
	if baseRaw == "" {
		var ok bool
		baseRaw, ok = defaultBaseURL(kind)
		if !ok {
			return nil, fmt.Errorf("providers: %s requires base_url", kind)
		}
	}
	base, allowLoopback, err := validateBaseURL(baseRaw, kind)
	if err != nil {
		return nil, err
	}

	cfg.Kind = kind
	if kind == KindCodexOAuth && strings.TrimSpace(cfg.Model) == "" {
		cfg.Model = DefaultCodexModel
	}
	return &gateway{
		kind:   kind,
		cfg:    cfg,
		base:   base,
		client: newSSRFClient(allowLoopback),
	}, nil
}
