package discovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type reqRecord struct {
	ToolID  string
	Path    string
	Header  http.Header
	Body    map[string]any
	RawBody []byte
}

type fakeTreg struct {
	t        *testing.T
	mu       sync.Mutex
	reqs     []reqRecord
	handlers map[string]http.HandlerFunc
}

func newFakeTreg(t *testing.T) (*fakeTreg, *httptest.Server) {
	t.Helper()
	f := &fakeTreg{t: t, handlers: map[string]http.HandlerFunc{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/call/") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		toolID := strings.TrimPrefix(r.URL.Path, "/call/")
		raw, _ := io.ReadAll(r.Body)
		var params map[string]any
		_ = json.Unmarshal(raw, &params)
		f.mu.Lock()
		f.reqs = append(f.reqs, reqRecord{
			ToolID:  toolID,
			Path:    r.URL.Path,
			Header:  r.Header.Clone(),
			Body:    params,
			RawBody: raw,
		})
		h := f.handlers[toolID]
		f.mu.Unlock()
		if h == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"unexpected_tool","message":"no handler for `+toolID+`"}}`)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeTreg) on(toolID string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[toolID] = h
}

func (f *fakeTreg) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func (f *fakeTreg) countFor(toolID string) int {
	return len(f.requestsFor(toolID))
}

func (f *fakeTreg) requestsFor(toolID string) []reqRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []reqRecord
	for _, r := range f.reqs {
		if r.ToolID == toolID {
			out = append(out, r)
		}
	}
	return out
}

func respond(w http.ResponseWriter, status int, headers map[string]string, body string) {
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func testClient(t *testing.T, base, token, endUser string, maxCost float64) Provider {
	t.Helper()
	p, err := NewTreg(Config{
		BaseURL:    base,
		Token:      token,
		EndUser:    endUser,
		MaxCostUSD: maxCost,
	})
	if err != nil {
		t.Fatalf("NewTreg: %v", err)
	}
	return p
}

func approx(got, want float64) bool {
	return math.Abs(got-want) < 1e-9
}

func TestNewTregDefaults(t *testing.T) {
	p, err := NewTreg(Config{BaseURL: "https://treg.to/"})
	if err != nil {
		t.Fatalf("NewTreg: %v", err)
	}
	c, ok := p.(*tregClient)
	if !ok {
		t.Fatalf("provider type = %T, want *tregClient", p)
	}
	if c.baseURL != "https://treg.to" {
		t.Errorf("baseURL = %q", c.baseURL)
	}
	if c.maxCost != 0.05 {
		t.Errorf("maxCost = %v, want 0.05", c.maxCost)
	}
	if c.httpClient == nil || c.httpClient.Timeout != 30*time.Second {
		t.Errorf("http timeout = %v, want 30s", c.httpClient.Timeout)
	}
	if c.cache == nil {
		t.Errorf("cache not wired")
	}

	p2, err := NewTreg(Config{})
	if err != nil {
		t.Fatalf("NewTreg empty config: %v", err)
	}
	c2 := p2.(*tregClient)
	if c2.baseURL != DefaultBaseURL {
		t.Errorf("default baseURL = %q, want %q", c2.baseURL, DefaultBaseURL)
	}
	if c2.maxCost != DefaultMaxCostUSD {
		t.Errorf("default maxCost = %v, want %v", c2.maxCost, DefaultMaxCostUSD)
	}

	if _, err := NewTreg(Config{BaseURL: "://bad"}); err == nil {
		t.Errorf("NewTreg accepted invalid base URL")
	}
}

func TestHeadersAndIdempotencyKey(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailVerify, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{
			"X-Treg-Cost-Micro": "5",
			"X-Treg-Call-Id":    "call_v0",
		}, `{"output":{"status":"valid"}}`)
	})
	p := testClient(t, srv.URL, "tok_secret", "org_99", 0.25)
	if _, err := p.VerifyEmail(context.Background(), "jane@acme.com"); err != nil {
		t.Fatalf("VerifyEmail: %v", err)
	}
	reqs := f.requestsFor(toolEmailVerify)
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	req := reqs[0]
	if got := req.Header.Get("Authorization"); got != "Bearer tok_secret" {
		t.Errorf("Authorization = %q", got)
	}
	if got := req.Header.Get("X-Treg-End-User"); got != "org_99" {
		t.Errorf("X-Treg-End-User = %q", got)
	}
	if got := req.Header.Get("X-Treg-Route-Max-Cost"); got != "0.25" {
		t.Errorf("X-Treg-Route-Max-Cost = %q", got)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	if req.Path != "/call/"+toolEmailVerify {
		t.Errorf("path = %q", req.Path)
	}
	if got := req.Body["email"]; got != "jane@acme.com" {
		t.Errorf("body email = %v", got)
	}
	body := []byte(`{"email":"jane@acme.com"}`)
	sum := sha256.Sum256(append([]byte(toolEmailVerify), body...))
	wantKey := "aran-" + hex.EncodeToString(sum[:])[:32]
	if got := req.Header.Get("Idempotency-Key"); got != wantKey {
		t.Errorf("Idempotency-Key = %q, want %q", got, wantKey)
	}
	if len(req.Header.Get("Idempotency-Key")) != 37 {
		t.Errorf("Idempotency-Key length = %d, want 37", len(req.Header.Get("Idempotency-Key")))
	}

	// Default max cost header is 0.05 when MaxCostUSD is 0.
	f2, srv2 := newFakeTreg(t)
	f2.on(toolEmailVerify, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"X-Treg-Result-State": "empty"}, `{}`)
	})
	p2 := testClient(t, srv2.URL, "tok", "", 0)
	if _, err := p2.VerifyEmail(context.Background(), "a@b.com"); err != nil {
		t.Fatalf("VerifyEmail default cost: %v", err)
	}
	req2 := f2.requestsFor(toolEmailVerify)[0]
	if got := req2.Header.Get("X-Treg-Route-Max-Cost"); got != "0.05" {
		t.Errorf("default max cost header = %q, want 0.05", got)
	}
	if got := req2.Header.Get("X-Treg-End-User"); got != "" {
		t.Errorf("X-Treg-End-User set when EndUser empty: %q", got)
	}
}

func TestIdempotencyKeyStableAcrossClients(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailVerify, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"X-Treg-Cost-Micro": "0"}, `{"output":{"status":"valid"}}`)
	})

	// Separate clients bypass each other's cache, so both hit the network.
	p1 := testClient(t, srv.URL, "tok", "", 0)
	p2 := testClient(t, srv.URL, "tok", "", 0)
	if _, err := p1.VerifyEmail(context.Background(), "same@acme.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := p2.VerifyEmail(context.Background(), "same@acme.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := p1.VerifyEmail(context.Background(), "other@acme.com"); err != nil {
		t.Fatal(err)
	}
	reqs := f.requestsFor(toolEmailVerify)
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	k0 := reqs[0].Header.Get("Idempotency-Key")
	k1 := reqs[1].Header.Get("Idempotency-Key")
	k2 := reqs[2].Header.Get("Idempotency-Key")
	if k0 == "" || k0 != k1 {
		t.Errorf("identical calls got different keys: %q vs %q", k0, k1)
	}
	if k0 == k2 {
		t.Errorf("different params got same key: %q", k0)
	}

	// Map key order must not change the canonical key.
	c := p1.(*tregClient)
	f.on(toolPeopleSearch, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"X-Treg-Result-State": "empty"}, `{}`)
	})
	if _, _, err := c.call(context.Background(), toolPeopleSearch, map[string]any{"b": 2, "a": 1}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.call(context.Background(), toolPeopleSearch, map[string]any{"a": 1, "b": 2}); err != nil {
		t.Fatal(err)
	}
	searchReqs := f.requestsFor(toolPeopleSearch)
	if len(searchReqs) != 2 {
		t.Fatalf("search requests = %d, want 2", len(searchReqs))
	}
	if searchReqs[0].Header.Get("Idempotency-Key") != searchReqs[1].Header.Get("Idempotency-Key") {
		t.Errorf("map order changed idempotency key")
	}
}

func TestFindContactsParsesContactsAndCosts(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{
			"X-Treg-Cost-Micro":  "4321",
			"X-Treg-Call-Id":     "call_find_1",
			"X-Treg-Routed-Tool": toolEmailFind,
		}, `{
			"output": {"email": "jane@acme.com", "first_name": "Jane", "verified": true},
			"raw": {"provider": "example"},
			"_treg": {
				"served_by": "example",
				"charged_micro": 9999,
				"call_id": "call_treg_ignored",
				"outcome": "found",
				"verification": {"verdict": "valid"}
			}
		}`)
	})
	f.on(toolPhoneFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{
			"X-Treg-Cost-Micro": "10",
			"X-Treg-Call-Id":    "call_phone_1",
		}, `{
			"output": {"phone": "+15555550123", "line_type": "mobile"},
			"_treg": {"verification": {"verdict": "unknown"}, "outcome": "ok"}
		}`)
	})

	p := testClient(t, srv.URL, "tok", "org_1", 0)
	q := Query{Name: "Jane Doe", Company: "Acme LLC", Domain: "acme.com"}
	res, err := p.FindContacts(context.Background(), q)
	if err != nil {
		t.Fatalf("FindContacts: %v", err)
	}
	if len(res.Calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(res.Calls))
	}
	if res.Calls[0].ToolID != toolEmailFind || res.Calls[0].CallID != "call_find_1" ||
		res.Calls[0].CostMicro != 4321 || res.Calls[0].Outcome != "found" {
		t.Errorf("email call record = %+v", res.Calls[0])
	}
	if res.Calls[1].ToolID != toolPhoneFind || res.Calls[1].CallID != "call_phone_1" ||
		res.Calls[1].CostMicro != 10 {
		t.Errorf("phone call record = %+v", res.Calls[1])
	}
	if res.CostMicro != 4331 {
		t.Errorf("CostMicro = %d, want 4331", res.CostMicro)
	}
	if len(res.Contacts) != 2 {
		t.Fatalf("contacts = %+v, want 2", res.Contacts)
	}
	byKind := map[string]Contact{}
	for _, c := range res.Contacts {
		byKind[c.Kind] = c
	}
	email := byKind["email"]
	if email.Value != "jane@acme.com" || email.Verification != "valid" ||
		email.Source != toolEmailFind || !approx(email.Confidence, 0.9) {
		t.Errorf("email contact = %+v", email)
	}
	phone := byKind["phone"]
	if phone.Value != "+15555550123" || phone.Verification != "unknown" ||
		phone.Source != toolPhoneFind || !approx(phone.Confidence, 0.3) {
		t.Errorf("phone contact = %+v", phone)
	}

	emailReq := f.requestsFor(toolEmailFind)[0]
	if got := emailReq.Body["full_name"]; got != "Jane Doe" {
		t.Errorf("email.find full_name = %v", got)
	}
	if got := emailReq.Body["domain"]; got != "acme.com" {
		t.Errorf("email.find domain = %v", got)
	}
	phoneReq := f.requestsFor(toolPhoneFind)[0]
	if got := phoneReq.Body["full_name"]; got != "Jane Doe" {
		t.Errorf("phone.find full_name = %v", got)
	}
}

func TestCostAndCallIDFallbackToTregMeta(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, nil, `{
			"output": {"email": "fallback@acme.com"},
			"_treg": {"charged_micro": 777, "call_id": "call_from_body", "outcome": "ok"}
		}`)
	})
	c := testClient(t, srv.URL, "tok", "", 0).(*tregClient)
	rec, _, err := c.call(context.Background(), toolEmailFind, map[string]any{"domain": "acme.com"})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if rec.CostMicro != 777 {
		t.Errorf("CostMicro = %d, want 777", rec.CostMicro)
	}
	if rec.CallID != "call_from_body" {
		t.Errorf("CallID = %q, want call_from_body", rec.CallID)
	}
	if rec.Outcome != "ok" {
		t.Errorf("Outcome = %q, want ok", rec.Outcome)
	}
}

func TestVerifyEmailCatchAll(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailVerify, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{
			"X-Treg-Cost-Micro": "55",
			"X-Treg-Call-Id":    "call_v1",
		}, `{
			"output": {"valid": false, "status": "catch_all", "score": 42},
			"_treg": {"verification": {"verdict": "catch_all"}, "outcome": "ok"}
		}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	v, err := p.VerifyEmail(context.Background(), "jane@acme.com")
	if err != nil {
		t.Fatalf("VerifyEmail: %v", err)
	}
	if v.Verdict != "catch_all" {
		t.Errorf("Verdict = %q, want catch_all", v.Verdict)
	}
	if len(v.Raw) == 0 || !strings.Contains(string(v.Raw), "catch_all") {
		t.Errorf("Raw = %q, want response body", string(v.Raw))
	}
	reqs := f.requestsFor(toolEmailVerify)
	if len(reqs) != 1 || reqs[0].Body["email"] != "jane@acme.com" {
		t.Errorf("verify requests = %+v", reqs)
	}
}

func TestVerifyEmailVerdictMapping(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "treg verdict wins over provider status",
			body: `{"output":{"status":"valid"},"_treg":{"verification":{"verdict":"risky"}}}`,
			want: "risky",
		},
		{
			name: "provider status mapped",
			body: `{"output":{"status":"accept_all"}}`,
			want: "catch_all",
		},
		{
			name: "no verdict field is unknown",
			body: `{"output":{"valid":true}}`,
			want: "unknown",
		},
		{
			name: "invalid mapped",
			body: `{"output":{"status":"undeliverable"}}`,
			want: "invalid",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakeTreg(t)
			f.on(toolEmailVerify, func(w http.ResponseWriter, r *http.Request) {
				respond(w, 200, nil, tc.body)
			})
			p := testClient(t, srv.URL, "tok", "", 0)
			v, err := p.VerifyEmail(context.Background(), "x@y.com")
			if err != nil {
				t.Fatalf("VerifyEmail: %v", err)
			}
			if v.Verdict != tc.want {
				t.Errorf("Verdict = %q, want %q", v.Verdict, tc.want)
			}
		})
	}
}

func TestError451OptedOut(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 451, map[string]string{
			"X-Treg-Error":   "1",
			"X-Treg-Call-Id": "call_451",
		}, `{"error":{"code":"opted_out","message":"person opted out"}}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	res, err := p.FindContacts(context.Background(), Query{Name: "Jane Doe"})
	if err == nil {
		t.Fatal("FindContacts returned nil error on 451")
	}
	if !errors.Is(err, ErrOptedOut) {
		t.Errorf("errors.Is(err, ErrOptedOut) = false: %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("errors.As *APIError failed: %T", err)
	}
	if apiErr.Status != 451 || apiErr.Code != "opted_out" ||
		apiErr.Message != "person opted out" || !apiErr.WhoseError {
		t.Errorf("APIError = %+v", apiErr)
	}
	if f.count() != 1 {
		t.Errorf("requests = %d, want 1 (no retry or other provider)", f.count())
	}
	if len(res.Calls) != 1 {
		t.Errorf("calls = %d, want 1", len(res.Calls))
	}
}

func TestError202Pending(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 202, map[string]string{
			"X-Treg-Call-Id":      "call_pending_9",
			"X-Treg-Result-State": "pending",
		}, `{"_treg":{"outcome":"pending","call_id":"call_pending_9"}}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	_, err := p.FindContacts(context.Background(), Query{Company: "Acme", Domain: "acme.com"})
	if err == nil {
		t.Fatal("FindContacts returned nil error on 202")
	}
	if !errors.Is(err, ErrPending) {
		t.Errorf("errors.Is(err, ErrPending) = false: %v", err)
	}
	var pending *PendingError
	if !errors.As(err, &pending) {
		t.Fatalf("errors.As *PendingError failed: %T", err)
	}
	if pending.CallID != "call_pending_9" {
		t.Errorf("PendingError.CallID = %q", pending.CallID)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 202 {
		t.Errorf("errors.As *APIError = %+v (err %v)", apiErr, err)
	}
	if f.count() != 1 {
		t.Errorf("requests = %d, want 1", f.count())
	}
}

func TestError402Budget(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 402, map[string]string{"X-Treg-Error": "1"},
			`{"code":"route_max_cost","message":"exceeds cap"}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	_, err := p.FindContacts(context.Background(), Query{Company: "Acme"})
	if err == nil {
		t.Fatal("FindContacts returned nil error on 402")
	}
	if !errors.Is(err, ErrBudget) {
		t.Errorf("errors.Is(err, ErrBudget) = false: %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("errors.As *APIError failed: %T", err)
	}
	if apiErr.Status != 402 || apiErr.Code != "route_max_cost" || !apiErr.WhoseError {
		t.Errorf("APIError = %+v", apiErr)
	}
	if f.count() != 1 {
		t.Errorf("requests = %d, want 1", f.count())
	}
}

func TestError429RateLimited(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailVerify, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 429, map[string]string{
			"Retry-After":  "7",
			"X-Treg-Error": "1",
		}, `{"error":{"code":"rate_limited","message":"slow down"}}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	_, err := p.VerifyEmail(context.Background(), "a@b.com")
	if err == nil {
		t.Fatal("VerifyEmail returned nil error on 429")
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Errorf("errors.Is(err, ErrRateLimited) = false: %v", err)
	}
	var rl *RateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("errors.As *RateLimitError failed: %T", err)
	}
	if rl.RetryAfter != 7*time.Second {
		t.Errorf("RetryAfter = %v, want 7s", rl.RetryAfter)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 429 || apiErr.Code != "rate_limited" {
		t.Errorf("APIError = %+v", apiErr)
	}
	if f.count() != 1 {
		t.Errorf("requests = %d, want 1", f.count())
	}

	if got := parseRetryAfter("", []byte(`{"retry_after":3}`)); got != 3*time.Second {
		t.Errorf("body retry_after = %v, want 3s", got)
	}
	date := time.Now().Add(20 * time.Second).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(date, nil); got <= 0 || got > 25*time.Second {
		t.Errorf("HTTP-date retry_after = %v", got)
	}
}

func TestEmptyResultStateIsValidMiss(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{
			"X-Treg-Result-State": "empty",
			"X-Treg-Cost-Micro":   "3",
			"X-Treg-Call-Id":      "call_empty",
		}, `{"output":{},"_treg":{"outcome":"empty"}}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	res, err := p.FindContacts(context.Background(), Query{Company: "Nobody Ltd"})
	if err != nil {
		t.Fatalf("FindContacts empty state returned error: %v", err)
	}
	if len(res.Contacts) != 0 {
		t.Errorf("contacts = %+v, want none", res.Contacts)
	}
	if len(res.Calls) != 1 || res.Calls[0].Outcome != "empty" ||
		res.Calls[0].CostMicro != 3 || res.Calls[0].CallID != "call_empty" {
		t.Errorf("calls = %+v", res.Calls)
	}
	if res.CostMicro != 3 {
		t.Errorf("CostMicro = %d, want 3", res.CostMicro)
	}

	// A provider 404 with result-state empty is also a valid miss.
	f2, srv2 := newFakeTreg(t)
	f2.on(toolEmailFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 404, map[string]string{"X-Treg-Result-State": "empty"}, `{"output":{}}`)
	})
	p2 := testClient(t, srv2.URL, "tok", "", 0)
	if _, err := p2.FindContacts(context.Background(), Query{Company: "Nobody Ltd"}); err != nil {
		t.Errorf("404 with empty state returned error: %v", err)
	}
}

func TestCacheAvoidsRepeatNetworkCalls(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolEmailVerify, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{
			"X-Treg-Cost-Micro": "99",
			"X-Treg-Call-Id":    "call_v1",
		}, `{"output":{"status":"valid"}}`)
	})
	f.on(toolEmailFind, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{
			"X-Treg-Cost-Micro": "123",
			"X-Treg-Call-Id":    "call_f1",
		}, `{"output":{"email":"jane@acme.com"},"_treg":{"verification":{"verdict":"valid"}}}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	ctx := context.Background()

	v1, err := p.VerifyEmail(ctx, "jane@acme.com")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := p.VerifyEmail(ctx, "jane@acme.com")
	if err != nil {
		t.Fatal(err)
	}
	if v1.Verdict != "valid" || v2.Verdict != "valid" {
		t.Errorf("verdicts = %q, %q", v1.Verdict, v2.Verdict)
	}
	if got := f.countFor(toolEmailVerify); got != 1 {
		t.Errorf("verify requests = %d, want 1 (second call cached)", got)
	}

	r1, err := p.FindContacts(ctx, Query{Company: "Acme", Domain: "acme.com"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := p.FindContacts(ctx, Query{Company: "Acme", Domain: "acme.com"})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.countFor(toolEmailFind); got != 1 {
		t.Errorf("email.find requests = %d, want 1 (second call cached)", got)
	}
	if len(r1.Contacts) != 1 || len(r2.Contacts) != 1 || r2.Contacts[0].Value != "jane@acme.com" {
		t.Errorf("cached contacts r1=%+v r2=%+v", r1.Contacts, r2.Contacts)
	}
	if r1.CostMicro != 123 || r2.CostMicro != 0 {
		t.Errorf("costs r1=%d r2=%d, want 123/0", r1.CostMicro, r2.CostMicro)
	}
	if len(r2.Calls) != 1 || r2.Calls[0].Outcome != "cache" || r2.Calls[0].CostMicro != 0 {
		t.Errorf("cached call record = %+v", r2.Calls)
	}

	// A different query is a cache miss.
	if _, err := p.FindContacts(ctx, Query{Company: "Beta", Domain: "beta.com"}); err != nil {
		t.Fatal(err)
	}
	if got := f.countFor(toolEmailFind); got != 2 {
		t.Errorf("email.find requests after new query = %d, want 2", got)
	}
}

func TestCacheUnitTTLAndCopies(t *testing.T) {
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	now := base
	c := NewCache(time.Hour)
	c.now = func() time.Time { return now }
	if _, ok := c.Get("missing"); ok {
		t.Fatal("Get on empty cache returned ok")
	}
	c.Put("k", []byte("value"))
	got, ok := c.Get("k")
	if !ok || string(got) != "value" {
		t.Fatalf("Get = %q, %v", got, ok)
	}
	got[0] = 'X'
	again, _ := c.Get("k")
	if string(again) != "value" {
		t.Errorf("cache exposed mutable slice: %q", again)
	}
	now = base.Add(59 * time.Minute)
	if _, ok := c.Get("k"); !ok {
		t.Errorf("entry expired early")
	}
	now = base.Add(61 * time.Minute)
	if _, ok := c.Get("k"); ok {
		t.Errorf("entry survived TTL")
	}

	var zero Cache
	zero.Put("key", []byte("v"))
	if v, ok := zero.Get("key"); !ok || string(v) != "v" {
		t.Errorf("zero-value Cache Get = %q, %v", v, ok)
	}
	if zero.effectiveTTL() != 24*time.Hour {
		t.Errorf("zero-value TTL = %v, want 24h", zero.effectiveTTL())
	}
}

func TestToolSelection(t *testing.T) {
	tests := []struct {
		name string
		q    Query
		want []string
	}{
		{"name selects email and phone find", Query{Name: "Jane"}, []string{toolEmailFind, toolPhoneFind}},
		{"company selects email find", Query{Company: "Acme"}, []string{toolEmailFind}},
		{"domain selects email find", Query{Domain: "acme.com"}, []string{toolEmailFind}},
		{"phone selects phone find", Query{Phone: "+15555550100"}, []string{toolPhoneFind}},
		{"email only falls back to people search", Query{Email: "a@b.com"}, []string{toolPeopleSearch}},
		{"address only falls back to people search", Query{Address: "1 Main St"}, []string{toolPeopleSearch}},
		{"empty falls back to people search", Query{}, []string{toolPeopleSearch}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := selectTools(tc.q)
			if len(got) != len(tc.want) {
				t.Fatalf("tools = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("tools[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestFindContactsToolRoutingAndParams(t *testing.T) {
	f, srv := newFakeTreg(t)
	empty := func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"X-Treg-Result-State": "empty"}, `{"output":{}}`)
	}
	for _, tool := range []string{toolEmailFind, toolPhoneFind, toolPeopleSearch} {
		f.on(tool, empty)
	}
	p := testClient(t, srv.URL, "tok", "", 0)
	ctx := context.Background()

	if _, err := p.FindContacts(ctx, Query{Email: "a@b.com", Phone: "+15555550100"}); err != nil {
		t.Fatalf("FindContacts: %v", err)
	}
	// Phone present selects phone.find; email/phone params are sent.
	if f.countFor(toolPhoneFind) != 1 {
		t.Errorf("phone.find count = %d, want 1", f.countFor(toolPhoneFind))
	}
	phoneReq := f.requestsFor(toolPhoneFind)[0]
	if phoneReq.Body["email"] != "a@b.com" || phoneReq.Body["phone"] != "+15555550100" {
		t.Errorf("phone.find params = %v", phoneReq.Body)
	}
	if f.countFor(toolPeopleSearch) != 0 || f.countFor(toolEmailFind) != 0 {
		t.Errorf("unexpected extra tools called: email=%d search=%d", f.countFor(toolEmailFind), f.countFor(toolPeopleSearch))
	}

	f2, srv2 := newFakeTreg(t)
	for _, tool := range []string{toolEmailFind, toolPhoneFind, toolPeopleSearch} {
		f2.on(tool, empty)
	}
	p2 := testClient(t, srv2.URL, "tok", "", 0)
	if _, err := p2.FindContacts(ctx, Query{Email: "a@b.com"}); err != nil {
		t.Fatalf("FindContacts people.search: %v", err)
	}
	searchReqs := f2.requestsFor(toolPeopleSearch)
	if len(searchReqs) != 1 {
		t.Fatalf("people.search count = %d, want 1", len(searchReqs))
	}
	if got := searchReqs[0].Body["q"]; got != "a@b.com" {
		t.Errorf("people.search q = %v, want a@b.com", got)
	}
}

func TestParseContactsLiberalAndScoring(t *testing.T) {
	raw := []byte(`{
		"output": {
			"people": [
				{
					"full_name": "Jane Doe",
					"role": "officer",
					"emails": ["jane@acme.com", {"email": "jane2@acme.com", "verification": {"verdict": "catch_all"}}],
					"phone_number": "+15555550001"
				},
				{"email": "bob@acme.com", "role": "Director", "email_status": "risky"},
				{"email": "dead@acme.com", "email_status": "invalid"},
				{"email": "jane@acme.com", "email_status": "catch_all"}
			]
		},
		"_treg": {"verification": {"verdict": "valid"}}
	}`)
	contacts := mergeContacts(nil, parseContacts(raw, toolEmailFind))
	byValue := map[string]Contact{}
	for _, c := range contacts {
		byValue[c.Value] = c
	}
	if len(contacts) != 5 {
		t.Fatalf("contacts = %d (%+v), want 5", len(contacts), contacts)
	}
	checks := []struct {
		value   string
		kind    string
		verdict string
		role    string
		conf    float64
	}{
		{"jane@acme.com", "email", "valid", "officer", 0.95},
		{"jane2@acme.com", "email", "catch_all", "", 0.5},
		{"+15555550001", "phone", "valid", "officer", 0.95},
		{"bob@acme.com", "email", "risky", "Director", 0.4},
		{"dead@acme.com", "email", "invalid", "", 0.0},
	}
	for _, want := range checks {
		got, ok := byValue[want.value]
		if !ok {
			t.Errorf("missing contact %q", want.value)
			continue
		}
		if got.Kind != want.kind || got.Verification != want.verdict || got.Role != want.role {
			t.Errorf("%q = %+v, want kind=%s verdict=%s role=%s", want.value, got, want.kind, want.verdict, want.role)
		}
		if !approx(got.Confidence, want.conf) {
			t.Errorf("%q confidence = %v, want %v", want.value, got.Confidence, want.conf)
		}
		if got.Source != toolEmailFind {
			t.Errorf("%q source = %q", want.value, got.Source)
		}
	}
	// Duplicate jane@acme.com must keep the higher-confidence valid row.
	if got := byValue["jane@acme.com"]; got.Verification != "valid" || !approx(got.Confidence, 0.95) {
		t.Errorf("duplicate merge kept wrong row: %+v", got)
	}

	// No verdict at all: unverified 0.2, founder bonus 0.05.
	rawNoVerdict := []byte(`{"output":{"contacts":[{"email":"x@y.com","role":"co-founder"},{"email":"z@y.com"}]}}`)
	got := parseContacts(rawNoVerdict, toolPeopleSearch)
	if len(got) != 2 {
		t.Fatalf("contacts = %+v, want 2", got)
	}
	if got[0].Verification != "unverified" || !approx(got[0].Confidence, 0.25) {
		t.Errorf("founder contact = %+v, want unverified 0.25", got[0])
	}
	if got[1].Verification != "unverified" || !approx(got[1].Confidence, 0.2) {
		t.Errorf("plain contact = %+v, want unverified 0.2", got[1])
	}
}

func TestResolveCompany(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolRegistry, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"X-Treg-Cost-Micro": "0"}, `{
			"output": {"data": [{
				"id": "co_abc",
				"jurisdiction": "us-de",
				"company_number": "1234567",
				"legal_name": "Acme LLC",
				"status": "active"
			}]}
		}`)
	})
	f.on(toolOfficers, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"X-Treg-Cost-Micro": "50000"}, `{
			"output": {"data": [
				{"name": "Jane Doe", "role": "Director"},
				{"name": "Bob Roe", "role": "Officer"}
			]}
		}`)
	})
	f.on(toolOwners, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"X-Treg-Cost-Micro": "50000"}, `{
			"output": {
				"data": [{"name": "Holding Co", "type": "company"}],
				"declared_ubo": [{"name": "Jane Doe"}],
				"calculated_ubo": []
			}
		}`)
	})

	p := testClient(t, srv.URL, "tok", "", 0)
	info, err := p.ResolveCompany(context.Background(), "Acme", "acme.com")
	if err != nil {
		t.Fatalf("ResolveCompany: %v", err)
	}
	if info.Name != "Acme LLC" || info.RegistryID != "1234567" || info.Status != "active" {
		t.Errorf("info = %+v", info)
	}
	if len(info.Officers) != 2 || info.Officers[0] != "Jane Doe" || info.Officers[1] != "Bob Roe" {
		t.Errorf("officers = %v", info.Officers)
	}
	if len(info.Owners) != 2 || info.Owners[0] != "Holding Co" || info.Owners[1] != "Jane Doe" {
		t.Errorf("owners = %v", info.Owners)
	}
	if got := f.count(); got != 3 {
		t.Fatalf("requests = %d, want 3", got)
	}
	regReq := f.requestsFor(toolRegistry)[0]
	if regReq.Body["query"] != "Acme" {
		t.Errorf("registry query = %v", regReq.Body)
	}
	offReq := f.requestsFor(toolOfficers)[0]
	if offReq.Body["jurisdiction"] != "us-de" || offReq.Body["company_number"] != "1234567" {
		t.Errorf("officers params = %v", offReq.Body)
	}

	// Second identical resolution is served from cache.
	info2, err := p.ResolveCompany(context.Background(), "Acme", "acme.com")
	if err != nil {
		t.Fatalf("ResolveCompany cached: %v", err)
	}
	if f.count() != 3 {
		t.Errorf("requests after cached company call = %d, want 3", f.count())
	}
	if info2.Name != "Acme LLC" || len(info2.Officers) != 2 || len(info2.Owners) != 2 {
		t.Errorf("cached info = %+v", info2)
	}
}

func TestResolveCompanyPartialFailure(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolRegistry, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, nil, `{"output":{"data":[{"jurisdiction":"us-de","company_number":"999","legal_name":"Acme LLC","status":"active"}]}}`)
	})
	f.on(toolOfficers, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 500, map[string]string{"X-Treg-Error": "1"}, `{"error":{"code":"provider_down","message":"boom"}}`)
	})
	f.on(toolOwners, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, nil, `{"output":{"owners":[{"name":"Owner One"}]}}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	info, err := p.ResolveCompany(context.Background(), "Acme", "")
	if err != nil {
		t.Fatalf("ResolveCompany partial failure returned error: %v", err)
	}
	if info.Name != "Acme LLC" || len(info.Officers) != 0 || len(info.Owners) != 1 || info.Owners[0] != "Owner One" {
		t.Errorf("partial info = %+v", info)
	}
}

func TestResolveCompanyAllFail(t *testing.T) {
	f, srv := newFakeTreg(t)
	fail := func(w http.ResponseWriter, r *http.Request) {
		respond(w, 500, map[string]string{"X-Treg-Error": "1"}, `{"error":{"code":"provider_down","message":"boom"}}`)
	}
	f.on(toolRegistry, fail)
	f.on(toolOfficers, fail)
	f.on(toolOwners, fail)
	p := testClient(t, srv.URL, "tok", "", 0)
	info, err := p.ResolveCompany(context.Background(), "Acme", "")
	if err == nil {
		t.Fatal("ResolveCompany returned nil error when all calls failed")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 500 {
		t.Errorf("err = %v, want *APIError 500", err)
	}
	if info.Name != "Acme" {
		t.Errorf("fallback name = %q, want Acme", info.Name)
	}
	if f.count() != 3 {
		t.Errorf("requests = %d, want 3", f.count())
	}
	offReq := f.requestsFor(toolOfficers)[0]
	if offReq.Body["company_name"] != "Acme" || offReq.Body["name"] != "Acme" {
		t.Errorf("fallback officers params = %v", offReq.Body)
	}
}

func TestResolveCompanyStopsOnFatalError(t *testing.T) {
	f, srv := newFakeTreg(t)
	f.on(toolRegistry, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, nil, `{"output":{"data":[{"jurisdiction":"us-de","company_number":"999","legal_name":"Acme LLC"}]}}`)
	})
	f.on(toolOfficers, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 402, map[string]string{"X-Treg-Error": "1"}, `{"code":"route_max_cost","message":"cap"}`)
	})
	f.on(toolOwners, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, nil, `{"output":{"owners":[]}}`)
	})
	p := testClient(t, srv.URL, "tok", "", 0)
	info, err := p.ResolveCompany(context.Background(), "Acme", "")
	if !errors.Is(err, ErrBudget) {
		t.Fatalf("err = %v, want ErrBudget", err)
	}
	if info.Name != "Acme LLC" {
		t.Errorf("partial info = %+v", info)
	}
	if f.countFor(toolOwners) != 0 {
		t.Errorf("owners called after fatal 402")
	}
}
