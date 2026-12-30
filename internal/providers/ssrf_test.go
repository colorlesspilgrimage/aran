package providers

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestNewUnknownKind(t *testing.T) {
	if _, err := New(Config{Kind: "bogus"}); err == nil {
		t.Fatal("expected error for unknown kind")
	}
}

func TestNewSSRFValidation(t *testing.T) {
	cases := []struct {
		name    string
		kind    string
		baseURL string
		wantErr bool
	}{
		{"metadata literal", KindOpenAI, "https://169.254.169.254/v1", true},
		{"metadata literal compat", KindOpenAICompat, "https://169.254.169.254/v1", true},
		{"private 10 compat", KindOpenAICompat, "https://10.0.0.5/v1", true},
		{"private 10 openai", KindOpenAI, "https://10.1.2.3/v1", true},
		{"private 172", KindOpenAICompat, "https://172.16.0.1/v1", true},
		{"private 192", KindOpenAICompat, "https://192.168.1.10/v1", true},
		{"link local v6", KindOpenAICompat, "https://[fe80::1]/v1", true},
		{"cgnat", KindOpenAICompat, "https://100.64.0.1/v1", true},
		{"http remote compat", KindOpenAICompat, "http://example.com/v1", true},
		{"http remote openai", KindOpenAI, "http://example.com/v1", true},
		{"http loopback openai not allowed", KindOpenAI, "http://127.0.0.1:11434/v1", true},
		{"metadata host", KindOpenAI, "https://metadata.google.internal/v1", true},
		{"bad scheme", KindOpenAICompat, "ftp://127.0.0.1/v1", true},
		{"userinfo", KindOpenAI, "https://user:pass@example.com/v1", true},
		{"query", KindOpenAI, "https://example.com/v1?x=1", true},
		{"compat missing base", KindOpenAICompat, "", true},

		{"https public openai", KindOpenAI, "https://api.openai.com/v1", false},
		{"https public anthropic", KindAnthropic, "https://api.anthropic.com", false},
		{"compat http loopback ip", KindOpenAICompat, "http://127.0.0.1:11434/v1", false},
		{"compat http localhost", KindOpenAICompat, "http://localhost:11434/v1", false},
		{"compat https loopback", KindOpenAICompat, "https://127.0.0.1:11434/v1", false},
		{"openai https localhost", KindOpenAI, "https://localhost:1234/v1", false},
		{"openai https v6 loopback", KindOpenAI, "https://[::1]:1234/v1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(Config{Kind: tc.kind, BaseURL: tc.baseURL, Model: "m"})
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s %s", tc.kind, tc.baseURL)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %s %s: %v", tc.kind, tc.baseURL, err)
			}
		})
	}
}

func TestDefaultBaseURLs(t *testing.T) {
	cases := []struct {
		kind string
		want string
	}{
		{KindOpenAI, "https://api.openai.com/v1"},
		{KindAnthropic, "https://api.anthropic.com"},
		{KindCodexOAuth, "https://chatgpt.com/backend-api/codex"},
		{KindClaudeOAuth, "https://api.anthropic.com"},
	}
	for _, tc := range cases {
		gw, err := New(Config{Kind: tc.kind, Model: "m"})
		if err != nil {
			t.Fatalf("%s: %v", tc.kind, err)
		}
		g := gw.(*gateway)
		if g.base.String() != tc.want {
			t.Errorf("%s base = %q, want %q", tc.kind, g.base.String(), tc.want)
		}
	}
}

func TestAllowedIP(t *testing.T) {
	i := func(s string) net.IP { return net.ParseIP(s) }
	cases := []struct {
		ip            net.IP
		allowLoopback bool
		want          bool
	}{
		{i("169.254.169.254"), false, false},
		{i("::ffff:169.254.169.254"), false, false},
		{i("10.0.0.1"), false, false},
		{i("172.16.5.5"), false, false},
		{i("192.168.0.1"), false, false},
		{i("127.0.0.1"), false, false},
		{i("127.0.0.1"), true, true},
		{i("::1"), true, true},
		{i("0.0.0.0"), false, false},
		{i("100.100.100.200"), false, false},
		{i("8.8.8.8"), false, true},
		{i("2606:4700:4700::1111"), false, true},
	}
	for _, tc := range cases {
		if got := allowedIP(tc.ip, tc.allowLoopback); got != tc.want {
			t.Errorf("allowedIP(%s, %v) = %v, want %v", tc.ip, tc.allowLoopback, got, tc.want)
		}
	}
}

func TestDialerRejectsBlockedAddresses(t *testing.T) {
	d := &ssrfDialer{allowLoopback: false, dialer: &net.Dialer{Timeout: time.Second}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, addr := range []string{
		"169.254.169.254:80",
		"169.254.170.2:80",
		"10.1.2.3:443",
		"172.16.0.1:443",
		"192.168.1.1:443",
		"127.0.0.1:80",
		"[::1]:80",
		"[fe80::1]:80",
		"100.64.0.1:80",
	} {
		_, err := d.DialContext(ctx, "tcp", addr)
		if err == nil {
			t.Errorf("expected dial error for %s", addr)
			continue
		}
		if !strings.Contains(err.Error(), "blocked") {
			t.Errorf("for %s got %v, want blocked error", addr, err)
		}
	}
}

func TestJoinEndpoint(t *testing.T) {
	g := func(u string) *gateway {
		gw, err := New(Config{Kind: KindAnthropic, BaseURL: u, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		return gw.(*gateway)
	}
	if got := joinEndpoint(g("https://api.anthropic.com").base, "/v1/messages"); got != "https://api.anthropic.com/v1/messages" {
		t.Errorf("got %q", got)
	}
	if got := joinEndpoint(g("https://api.anthropic.com/v1").base, "/v1/messages"); got != "https://api.anthropic.com/v1/messages" {
		t.Errorf("got %q", got)
	}
	if got := joinEndpoint(g("https://api.anthropic.com/").base, "/v1/messages"); got != "https://api.anthropic.com/v1/messages" {
		t.Errorf("got %q", got)
	}
}
