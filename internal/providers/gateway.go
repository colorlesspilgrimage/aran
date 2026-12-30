package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Provider kind constants accepted by New and RefreshOAuth.
const (
	KindOpenAI       = "openai"
	KindAnthropic    = "anthropic"
	KindOpenAICompat = "openai_compat"
	KindCodexOAuth   = "codex_oauth"
	KindClaudeOAuth  = "claude_oauth"
)

// DefaultCodexModel is used by codex_oauth when Config.Model is empty.
const DefaultCodexModel = "gpt-5-codex"

const (
	maxResponseBytes = 16 << 20
	maxErrorBytes    = 2048
)

// HTTPError describes a non-2xx response from a provider. Body is truncated
// and never contains request headers or credentials.
type HTTPError struct {
	Provider   string
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("providers: %s: HTTP %d", e.Provider, e.StatusCode)
	}
	return fmt.Sprintf("providers: %s: HTTP %d: %s", e.Provider, e.StatusCode, e.Body)
}

type gateway struct {
	kind   string
	cfg    Config
	base   *url.URL
	client *http.Client
}

func (g *gateway) Name() string { return g.kind }

func defaultBaseURL(kind string) (string, bool) {
	switch kind {
	case KindOpenAI:
		return "https://api.openai.com/v1", true
	case KindAnthropic, KindClaudeOAuth:
		return "https://api.anthropic.com", true
	case KindCodexOAuth:
		return "https://chatgpt.com/backend-api/codex", true
	default:
		return "", false
	}
}

// joinEndpoint joins a provider base URL with an API path without producing
// duplicated version segments (e.g. base ".../v1" + "/v1/messages").
func joinEndpoint(base *url.URL, elem string) string {
	u := *base
	basePath := strings.TrimRight(u.Path, "/")
	elem = "/" + strings.TrimLeft(elem, "/")
	if strings.HasSuffix(basePath, "/v1") && strings.HasPrefix(elem, "/v1/") {
		u.Path = basePath + strings.TrimPrefix(elem, "/v1")
	} else {
		u.Path = basePath + elem
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func (g *gateway) setAuthHeaders(req *http.Request) {
	switch g.kind {
	case KindOpenAI, KindOpenAICompat:
		if g.cfg.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+g.cfg.APIKey)
		}
	case KindAnthropic:
		if g.cfg.APIKey != "" {
			req.Header.Set("x-api-key", g.cfg.APIKey)
		}
		req.Header.Set("anthropic-version", anthropicVersion)
	case KindClaudeOAuth:
		if g.cfg.AccessToken != "" {
			req.Header.Set("Authorization", "Bearer "+g.cfg.AccessToken)
		}
		req.Header.Set("anthropic-version", anthropicVersion)
		req.Header.Set("anthropic-beta", claudeOAuthBeta)
		req.Header.Set("User-Agent", claudeCLIUserAgent)
	case KindCodexOAuth:
		if g.cfg.AccessToken != "" {
			req.Header.Set("Authorization", "Bearer "+g.cfg.AccessToken)
		}
		if g.cfg.AccountID != "" {
			req.Header.Set("ChatGPT-Account-ID", g.cfg.AccountID)
		}
		req.Header.Set("originator", codexOriginator)
	}
}

func (g *gateway) newRequest(ctx context.Context, method, path string, payload any) (*http.Request, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("providers: encode request: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, joinEndpoint(g.base, path), body)
	if err != nil {
		return nil, fmt.Errorf("providers: build request: %w", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	g.setAuthHeaders(req)
	return req, nil
}

func (g *gateway) roundTrip(req *http.Request) (*http.Response, error) {
	resp, err := g.client.Do(req)
	if err != nil {
		// Do not include request headers (Authorization / x-api-key) in errors.
		return nil, fmt.Errorf("providers: %s request failed: %w", g.kind, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
		return nil, &HTTPError{
			Provider:   g.kind,
			StatusCode: resp.StatusCode,
			Body:       strings.TrimSpace(string(data)),
		}
	}
	return resp, nil
}

// send performs a single JSON request and returns the raw response body.
func (g *gateway) send(ctx context.Context, method, path string, payload any) ([]byte, error) {
	req, err := g.newRequest(ctx, method, path, payload)
	if err != nil {
		return nil, err
	}
	resp, err := g.roundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("providers: %s read response: %w", g.kind, err)
	}
	return data, nil
}

func (g *gateway) latencySince(start time.Time) int64 {
	ms := time.Since(start).Milliseconds()
	if ms < 0 {
		return 0
	}
	return ms
}

func decodeJSON(data []byte, out any) error {
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("providers: decode response: %w", err)
	}
	return nil
}

func validateSchema(schema json.RawMessage) error {
	if len(bytes.TrimSpace(schema)) == 0 {
		return nil
	}
	if !json.Valid(schema) {
		return errors.New("providers: request schema is not valid JSON")
	}
	return nil
}

func maxTokensOrDefault(n int) int {
	if n <= 0 {
		return 1024
	}
	return n
}

// extractJSON returns schema-ready JSON from model text, tolerating a single
// surrounding Markdown code fence. It returns nil when the text is not JSON.
func extractJSON(text string) json.RawMessage {
	t := strings.TrimSpace(text)
	if strings.HasPrefix(t, "```") {
		if i := strings.IndexByte(t, '\n'); i >= 0 {
			t = t[i+1:]
		}
		t = strings.TrimSpace(t)
		t = strings.TrimSuffix(t, "```")
		t = strings.TrimSpace(t)
	}
	if t == "" || !json.Valid([]byte(t)) {
		return nil
	}
	return json.RawMessage(t)
}

func (g *gateway) fillResponse(resp *Response, model string, schema json.RawMessage, text string, inTok, outTok int, start time.Time) {
	if resp.Model == "" {
		resp.Model = g.cfg.Model
	}
	if resp.Model == "" {
		resp.Model = model
	}
	resp.Provider = g.kind
	resp.Text = text
	resp.InputTokens = inTok
	resp.OutputTokens = outTok
	resp.CostMicro = ComputeCost(resp.Model, inTok, outTok)
	resp.LatencyMS = g.latencySince(start)
	if len(schema) > 0 && resp.JSON == nil {
		resp.JSON = extractJSON(text)
	}
}
