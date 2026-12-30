package server

import (
	"net/http"
	"testing"
)

func TestInviteLinkRedirectsToSPA(t *testing.T) {
	e := newTestEnv(t, true)
	rec := e.do(http.MethodGet, "/invite/tok_abc123", nil, nil, "")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/ui/?invite=tok_abc123" {
		t.Fatalf("Location = %q, want /ui/?invite=tok_abc123", loc)
	}
}
