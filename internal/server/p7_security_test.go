package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecurityHeadersPresent(t *testing.T) {
	e := newTestEnv(t, true)
	rec := e.do(http.MethodGet, "/api/health", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
		"Content-Security-Policy": "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
			"img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if pp := rec.Header().Get("Permissions-Policy"); !strings.Contains(pp, "camera=()") || !strings.Contains(pp, "geolocation=()") {
		t.Errorf("Permissions-Policy = %q", pp)
	}
	if hsts := rec.Header().Get("Strict-Transport-Security"); hsts != "" {
		t.Errorf("plain HTTP response has HSTS %q", hsts)
	}

	// HSTS is added when the request is TLS-terminated directly.
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.TLS = &tls.ConnectionState{}
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if hsts := rec.Header().Get("Strict-Transport-Security"); !strings.Contains(hsts, "max-age=") {
		t.Errorf("TLS HSTS = %q", hsts)
	}

	// HSTS is also added behind a TLS-terminating proxy.
	req = httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if hsts := rec.Header().Get("Strict-Transport-Security"); !strings.Contains(hsts, "max-age=") {
		t.Errorf("forwarded HTTPS HSTS = %q", hsts)
	}

	// Error responses carry the same headers.
	rec = e.do(http.MethodGet, "/api/not-a-route", nil, nil, "")
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("404 missing security headers: %v", rec.Header())
	}
}

func TestSecurityHeadersOnApprovalActHTML(t *testing.T) {
	e := newP5Env(t)
	rec := e.do(http.MethodGet, "/api/approvals/act?token=invalid", nil, nil, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("act status = %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("content-type = %q, want HTML", ct)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("X-Frame-Options = %q", rec.Header().Get("X-Frame-Options"))
	}
	if rec.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
		t.Errorf("CSP = %q", rec.Header().Get("Content-Security-Policy"))
	}
}

func TestCSRFOriginCheck(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")

	send := func(method, path string, body any, c *http.Cookie, bearer, origin, referer string) *httptest.ResponseRecorder {
		var r *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		} else {
			r = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, r)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if c != nil {
			req.AddCookie(c)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}

	// Cross-origin cookie mutation is refused.
	rec := send(http.MethodPost, "/api/orgs", map[string]string{"name": "Evil"}, cookie, "", "http://evil.example", "")
	if code := wantError(t, rec, http.StatusForbidden); code != "cross_origin" {
		t.Fatalf("cross-origin code = %q", code)
	}
	// Cross-origin Referer (no Origin) is refused.
	rec = send(http.MethodPost, "/api/orgs", map[string]string{"name": "Evil"}, cookie, "", "", "http://evil.example/x")
	if code := wantError(t, rec, http.StatusForbidden); code != "cross_origin" {
		t.Fatalf("cross-origin referer code = %q", code)
	}
	// Refused request did not mutate anything.
	rec = e.do(http.MethodGet, "/api/me", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/me after rejected CSRF = %d", rec.Code)
	}

	// Same-origin Origin and Referer are allowed.
	rec = send(http.MethodPost, "/api/orgs", map[string]string{"name": "Same"}, cookie, "", "http://example.com", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("same-origin origin = %d body %s", rec.Code, rec.Body.String())
	}
	rec = send(http.MethodPost, "/api/orgs", map[string]string{"name": "Same2"}, cookie, "", "", "http://example.com/ui/")
	if rec.Code != http.StatusCreated {
		t.Fatalf("same-origin referer = %d body %s", rec.Code, rec.Body.String())
	}

	// Missing Origin and Referer (curl, tests) are allowed.
	rec = send(http.MethodPost, "/api/orgs", map[string]string{"name": "Curl"}, cookie, "", "", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("missing origin = %d body %s", rec.Code, rec.Body.String())
	}

	// Origin with "null" is rejected for cookie-auth mutations.
	rec = send(http.MethodPost, "/api/orgs", map[string]string{"name": "Null"}, cookie, "", "null", "")
	if code := wantError(t, rec, http.StatusForbidden); code != "cross_origin" {
		t.Fatalf("null origin code = %q", code)
	}

	// Non-mutating requests are not blocked.
	rec = send(http.MethodGet, "/api/health", nil, cookie, "", "http://evil.example", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET with cross-origin = %d", rec.Code)
	}

	// Bearer-authenticated requests are not CSRF-able and are allowed.
	const rawToken = "csrf-bearer-token"
	if _, err := e.fc.CreateAPIToken(context.Background(), org.ID, owner.ID, "cli", hashToken(rawToken)); err != nil {
		t.Fatal(err)
	}
	rec = send(http.MethodPost, "/api/orgs", map[string]string{"name": "BearerOrg"}, nil, rawToken, "http://evil.example", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("bearer with cross-origin = %d body %s", rec.Code, rec.Body.String())
	}

	// The Stripe webhook is server-to-server and exempt even if a cookie rides along.
	rec = send(http.MethodPost, "/api/webhooks/stripe/"+string(org.ID), nil, cookie, "", "http://evil.example", "")
	if rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "cross_origin") {
		t.Fatalf("stripe webhook rejected by CSRF guard: %d %s", rec.Code, rec.Body.String())
	}

	// Cross-origin logout is rejected and session survives.
	rec = send(http.MethodPost, "/api/auth/logout", nil, cookie, "", "http://evil.example", "")
	if code := wantError(t, rec, http.StatusForbidden); code != "cross_origin" {
		t.Fatalf("cross-origin logout code = %q", code)
	}
	rec = e.do(http.MethodGet, "/api/me", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("session gone after rejected logout: %d", rec.Code)
	}
}

func TestVerifyRateLimit(t *testing.T) {
	e := newTestEnv(t, true)
	send := func(xff string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/verify",
			strings.NewReader(`{"email":"nobody@example.com","code":"000000"}`))
		req.Header.Set("Content-Type", "application/json")
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 10; i++ {
		rec := send("203.0.113.9, 10.0.0.1")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("verify %d = %d body %s", i+1, rec.Code, rec.Body.String())
		}
	}
	rec := send("203.0.113.9, 10.0.0.1")
	if code := wantError(t, rec, http.StatusTooManyRequests); code != "rate_limited" {
		t.Fatalf("verify limit code = %q", code)
	}
	rec = send("203.0.113.10, 10.0.0.1")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("different IP verify = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestLoginRotatesSessionIDAndExpires(t *testing.T) {
	e := newTestEnv(t, true)
	e.seedUser("rot@example.com")
	ctx := context.Background()

	loginOnce := func() *http.Cookie {
		if err := e.fc.CreateLoginCode(ctx, "rot@example.com", hashToken("123456"), e.fc.now().Add(10*time.Minute)); err != nil {
			t.Fatal(err)
		}
		rec := e.do(http.MethodPost, "/api/auth/verify", map[string]string{"email": "rot@example.com", "code": "123456"}, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("verify = %d body %s", rec.Code, rec.Body.String())
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == sessionCookieName {
				return c
			}
		}
		t.Fatal("no session cookie")
		return nil
	}
	c1 := loginOnce()
	c2 := loginOnce()
	if c1.Value == c2.Value {
		t.Fatal("login did not rotate session id")
	}
	// Both are distinct valid sessions.
	if rec := e.do(http.MethodGet, "/api/me", nil, c1, ""); rec.Code != http.StatusOK {
		t.Fatalf("first session invalid: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, "/api/me", nil, c2, ""); rec.Code != http.StatusOK {
		t.Fatalf("second session invalid: %d", rec.Code)
	}
	// Expire the session row server-side: the cookie is rejected.
	rec0 := e.fc.sessions[hashToken(c2.Value)]
	rec0.expires = e.fc.now().Add(-time.Hour)
	e.fc.sessions[hashToken(c2.Value)] = rec0
	rec := e.do(http.MethodGet, "/api/me", nil, c2, "")
	wantError(t, rec, http.StatusUnauthorized)
	// Restore time and logout: the server-side row is deleted too.
	rec0.expires = e.fc.now().Add(sessionTTL)
	e.fc.sessions[hashToken(c2.Value)] = rec0
	rec = e.do(http.MethodPost, "/api/auth/logout", nil, c2, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", rec.Code)
	}
	if _, ok := e.fc.sessions[hashToken(c2.Value)]; ok {
		t.Fatal("logout did not delete server-side session")
	}
}
