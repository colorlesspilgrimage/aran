package webhook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/netguard"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func TestDispatchRefusesLoopbackTarget(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	repo := newFakeRepo()
	repo.add(types.WebhookOut{
		ID:      "wh_ssrf_loopback",
		Event:   "case.transition",
		Payload: `{"event":"case.transition"}`,
		URL:     srv.URL,
		State:   "pending",
	})

	// nil client uses the SSRF-hardened default transport.
	d := New(repo, nil, time.Now)
	delivered, failed, err := d.Dispatch(context.Background(), 10)
	if err == nil {
		t.Fatal("Dispatch error = nil, want blocked-target error")
	}
	if !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("error = %v, want blocked-target error", err)
	}
	if delivered != 0 || failed != 1 {
		t.Fatalf("delivered=%d failed=%d, want 0/1", delivered, failed)
	}
	if hits != 0 {
		t.Fatalf("loopback webhook server hits = %d, want 0", hits)
	}
	w := repo.rows["wh_ssrf_loopback"]
	if w.State != "failed" || w.Attempts != 1 {
		t.Fatalf("row = %+v, want failed attempts=1", w)
	}
}

func TestDispatchRefusesBlockedPrivateTargetsAndSchemes(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{"private 10", "http://10.0.0.5/hook"},
		{"private 172", "http://172.16.0.5/hook"},
		{"private 192", "http://192.168.1.5/hook"},
		{"link local metadata", "http://169.254.169.254/latest/meta-data/"},
		{"ipv6 loopback", "http://[::1]:8080/hook"},
		{"ipv6 ula", "http://[fc00::1]/hook"},
		{"file scheme", "file:///etc/passwd"},
		{"ftp scheme", "ftp://example.com/hook"},
		{"credentials", "http://user:pass@example.com/hook"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeRepo()
			repo.add(types.WebhookOut{
				ID: "wh_bad", Event: "case.transition", Payload: `{}`, URL: tc.url, State: "pending",
			})
			d := New(repo, nil, time.Now)
			delivered, failed, err := d.Dispatch(context.Background(), 10)
			if err == nil {
				t.Fatal("Dispatch error = nil, want refusal")
			}
			if delivered != 0 || failed != 1 {
				t.Fatalf("delivered=%d failed=%d, want 0/1", delivered, failed)
			}
			w := repo.rows["wh_bad"]
			if w.State != "failed" || w.Attempts != 1 {
				t.Fatalf("row = %+v, want failed attempts=1", w)
			}
		})
	}
}

func TestDispatchDoesNotFollowRedirects(t *testing.T) {
	var targetHits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	repo := newFakeRepo()
	repo.add(types.WebhookOut{
		ID: "wh_redirect", Event: "case.transition", Payload: `{}`, URL: redirector.URL, State: "pending",
	})
	// Allow loopback for this test so the redirector is reachable; the client
	// must still refuse to follow the 302.
	d := New(repo, netguard.NewHTTPClient(true, time.Second), time.Now)
	delivered, failed, _ := d.Dispatch(context.Background(), 10)
	if delivered != 0 || failed != 1 || targetHits != 0 {
		t.Fatalf("delivered=%d failed=%d targetHits=%d, want 0/1/0", delivered, failed, targetHits)
	}
}
