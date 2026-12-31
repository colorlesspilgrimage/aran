package netguard

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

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
		{i("::1"), false, false},
		{i("::1"), true, true},
		{i("0.0.0.0"), false, false},
		{i("100.100.100.200"), false, false},
		{i("fc00::1"), false, false},
		{i("fe80::1"), false, false},
		{i("8.8.8.8"), false, true},
		{i("2606:4700:4700::1111"), false, true},
	}
	for _, tc := range cases {
		if got := AllowedIP(tc.ip, tc.allowLoopback); got != tc.want {
			t.Errorf("AllowedIP(%s, %v) = %v, want %v", tc.ip, tc.allowLoopback, got, tc.want)
		}
	}
}

func TestParseURL(t *testing.T) {
	ok := []string{
		"https://example.com/hook",
		"http://example.com:8080/hook",
	}
	for _, raw := range ok {
		if _, err := ParseURL(raw); err != nil {
			t.Errorf("ParseURL(%q) error: %v", raw, err)
		}
	}
	bad := []string{
		"",
		"/relative",
		"ftp://example.com/hook",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"https://user:pass@example.com/hook",
		"https://metadata.google.internal/computeMetadata/v1/",
	}
	for _, raw := range bad {
		if _, err := ParseURL(raw); err == nil {
			t.Errorf("ParseURL(%q) = nil error, want rejection", raw)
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

func TestClientBlocksLoopbackAndRedirects(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()

	client := NewHTTPClient(false, time.Second)
	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Do(req); err == nil {
		t.Fatal("client.Do to loopback succeeded, want blocked error")
	} else if !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("err = %v, want blocked error", err)
	}
	if hits != 0 {
		t.Fatalf("loopback server hits = %d, want 0", hits)
	}
}
