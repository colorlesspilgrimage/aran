package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// ErrNoRefresh is returned by RefreshOAuth when the provider kind is not a
// refreshable OAuth provider or Config.RefreshToken is empty.
var ErrNoRefresh = errors.New("providers: no refresh token available")

// Placeholder OAuth client IDs. These are public client identifiers, not
// secrets, and MUST be replaced with the registered public client IDs for the
// relevant CLI apps before a production deployment. They are placeholders so
// that no credential material is baked into this package.
const (
	codexOAuthClientID  = "codex-cli-placeholder"
	claudeOAuthClientID = "claude-cli-placeholder"
)

// Token endpoints. Package variables so tests can point them at an httptest
// server; deployments normally leave them at the provider defaults.
var (
	oauthCodexTokenURL  = "https://auth.openai.com/oauth/token"
	oauthClaudeTokenURL = "https://console.anthropic.com/v1/oauth/token"

	// newOAuthHTTPClient builds the SSRF-safe client used for token exchange.
	// It is a variable so tests can inject an httptest TLS client.
	newOAuthHTTPClient = func(endpoint string) (*http.Client, error) {
		_, allowLoopback, err := validateBaseURL(endpoint, KindCodexOAuth)
		if err != nil {
			return nil, err
		}
		return newSSRFClient(allowLoopback), nil
	}
)

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}

// RefreshOAuth exchanges cfg.RefreshToken for a new access token for the
// codex_oauth and claude_oauth providers, returning an updated copy of cfg.
// It returns ErrNoRefresh for any other kind or when RefreshToken is empty.
func RefreshOAuth(ctx context.Context, cfg Config) (Config, error) {
	kind := strings.ToLower(strings.TrimSpace(cfg.Kind))
	var endpoint, clientID string
	switch kind {
	case KindCodexOAuth:
		endpoint, clientID = oauthCodexTokenURL, codexOAuthClientID
	case KindClaudeOAuth:
		endpoint, clientID = oauthClaudeTokenURL, claudeOAuthClientID
	default:
		return cfg, fmt.Errorf("%w: kind %q is not refreshable", ErrNoRefresh, cfg.Kind)
	}
	if strings.TrimSpace(cfg.RefreshToken) == "" {
		return cfg, ErrNoRefresh
	}
	client, err := newOAuthHTTPClient(endpoint)
	if err != nil {
		return cfg, err
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", cfg.RefreshToken)
	form.Set("client_id", clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return cfg, fmt.Errorf("providers: build oauth refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return cfg, fmt.Errorf("providers: oauth refresh failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return cfg, fmt.Errorf("providers: oauth refresh read: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > maxErrorBytes {
			msg = msg[:maxErrorBytes]
		}
		return cfg, fmt.Errorf("providers: oauth refresh HTTP %d: %s", resp.StatusCode, msg)
	}
	var tok oauthTokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return cfg, fmt.Errorf("providers: oauth refresh decode: %w", err)
	}
	if tok.AccessToken == "" {
		return cfg, errors.New("providers: oauth refresh response missing access_token")
	}
	ml := cfg
	ml.Kind = kind
	ml.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		ml.RefreshToken = tok.RefreshToken
	}
	return ml, nil
}
