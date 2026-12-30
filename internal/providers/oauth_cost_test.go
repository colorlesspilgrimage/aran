package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPriceTableAndComputeCost(t *testing.T) {
	if len(PriceTable) < 5 {
		t.Fatalf("PriceTable has only %d entries", len(PriceTable))
	}
	for model, p := range PriceTable {
		if p.InputUSDPerMTok <= 0 || p.OutputUSDPerMTok <= 0 {
			t.Errorf("price for %s is not positive: %+v", model, p)
		}
	}
	if got := ComputeCost("gpt-4o-mini", 100, 50); got != 45 {
		t.Errorf("gpt-4o-mini cost = %d, want 45", got)
	}
	if got := ComputeCost("claude-sonnet-4-5", 1_000_000, 0); got != 3_000_000 {
		t.Errorf("claude-sonnet-4-5 cost = %d, want 3000000", got)
	}
	if got := ComputeCost("unknown-model", 1000, 1000); got != 0 {
		t.Errorf("unknown model cost = %d, want 0", got)
	}
	if got := ComputeCost("gpt-4o-mini", -5, 0); got != 0 {
		t.Errorf("negative tokens cost = %d, want 0", got)
	}
	if p, ok := PriceFor("gpt-4o"); !ok || p.InputUSDPerMTok != 2.5 {
		t.Errorf("PriceFor(gpt-4o) = %+v, %v", p, ok)
	}
	if _, ok := PriceFor("nope"); ok {
		t.Errorf("PriceFor(nope) reported present")
	}
}

func TestRefreshOAuthNoRefresh(t *testing.T) {
	cases := []Config{
		{Kind: KindOpenAI, RefreshToken: "r"},
		{Kind: KindAnthropic, RefreshToken: "r"},
		{Kind: KindOpenAICompat, RefreshToken: "r"},
		{Kind: KindCodexOAuth},
		{Kind: KindClaudeOAuth, RefreshToken: "   "},
	}
	for _, cfg := range cases {
		if _, err := RefreshOAuth(context.Background(), cfg); !errors.Is(err, ErrNoRefresh) {
			t.Errorf("%s: err = %v, want ErrNoRefresh", cfg.Kind, err)
		}
	}
}

func TestRefreshOAuthSuccess(t *testing.T) {
	cases := []struct {
		name         string
		kind         string
		wantClientID string
	}{
		{"codex", KindCodexOAuth, "codex-cli-placeholder"},
		{"claude", KindClaudeOAuth, "claude-cli-placeholder"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotGrant, gotRefresh, gotClientID string
			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method = %s", r.Method)
				}
				if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
					t.Errorf("Content-Type = %q", ct)
				}
				data, _ := url.ParseQuery(readRawBody(t, r))
				gotGrant = data.Get("grant_type")
				gotRefresh = data.Get("refresh_token")
				gotClientID = data.Get("client_id")
				fmt.Fprint(w, `{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer","expires_in":3600}`)
			}))
			defer ts.Close()

			oldCodex, oldClaude := oauthCodexTokenURL, oauthClaudeTokenURL
			oldClient := newOAuthHTTPClient
			t.Cleanup(func() {
				oauthCodexTokenURL, oauthClaudeTokenURL = oldCodex, oldClaude
				newOAuthHTTPClient = oldClient
			})
			oauthCodexTokenURL = ts.URL + "/oauth/token"
			oauthClaudeTokenURL = ts.URL + "/oauth/token"
			newOAuthHTTPClient = func(string) (*http.Client, error) { return ts.Client(), nil }

			cfg := Config{Kind: tc.kind, BaseURL: "https://api.example.com", Model: "m", AccessToken: "old-access", RefreshToken: "old-refresh"}
			updated, err := RefreshOAuth(context.Background(), cfg)
			if err != nil {
				t.Fatalf("RefreshOAuth: %v", err)
			}
			if gotGrant != "refresh_token" {
				t.Errorf("grant_type = %q", gotGrant)
			}
			if gotRefresh != "old-refresh" {
				t.Errorf("refresh_token = %q", gotRefresh)
			}
			if gotClientID != tc.wantClientID {
				t.Errorf("client_id = %q, want %q", gotClientID, tc.wantClientID)
			}
			if updated.AccessToken != "new-access" {
				t.Errorf("AccessToken = %q", updated.AccessToken)
			}
			if updated.RefreshToken != "new-refresh" {
				t.Errorf("RefreshToken = %q", updated.RefreshToken)
			}
			if updated.Kind != tc.kind || updated.Model != "m" || updated.BaseURL != "https://api.example.com" {
				t.Errorf("config not preserved: %+v", updated)
			}
			if cfg.AccessToken != "old-access" || cfg.RefreshToken != "old-refresh" {
				t.Errorf("input config mutated: %+v", cfg)
			}
		})
	}
}

func TestRefreshOAuthErrorStatus(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant"}`)
	}))
	defer ts.Close()
	oldCodex := oauthCodexTokenURL
	oldClient := newOAuthHTTPClient
	t.Cleanup(func() {
		oauthCodexTokenURL = oldCodex
		newOAuthHTTPClient = oldClient
	})
	oauthCodexTokenURL = ts.URL + "/oauth/token"
	newOAuthHTTPClient = func(string) (*http.Client, error) { return ts.Client(), nil }

	_, err := RefreshOAuth(context.Background(), Config{Kind: KindCodexOAuth, RefreshToken: "r"})
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("err = %v, want HTTP 400 error", err)
	}
}

func readRawBody(t *testing.T, r *http.Request) string {
	t.Helper()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
