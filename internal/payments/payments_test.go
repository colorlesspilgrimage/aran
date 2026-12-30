package payments

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const webhookSecret = "whsec_test_secret"

func TestNewRejectsBlankKey(t *testing.T) {
	for _, key := range []string{"", "   ", "\t\n"} {
		c, err := New(key)
		if !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("New(%q) err = %v, want ErrNotConfigured", key, err)
		}
		if c != nil {
			t.Fatalf("New(%q) returned non-nil client", key)
		}
	}
}

func TestNewDefaultsAndOptions(t *testing.T) {
	c, err := New("sk_test_123")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if c.baseURL != "https://api.stripe.com" {
		t.Errorf("baseURL = %q", c.baseURL)
	}
	if c.http == nil || c.http.Timeout != 15*time.Second {
		t.Errorf("default http timeout = %v, want 15s", c.http)
	}

	custom := &http.Client{Timeout: time.Second}
	c2, err := New("  sk_test_456  ", WithBaseURL("http://example.test/"), WithHTTPClient(custom))
	if err != nil {
		t.Fatalf("New with opts: %v", err)
	}
	if c2.apiKey != "sk_test_456" {
		t.Errorf("apiKey = %q", c2.apiKey)
	}
	if c2.baseURL != "http://example.test" {
		t.Errorf("baseURL = %q", c2.baseURL)
	}
	if c2.http != custom {
		t.Error("WithHTTPClient not applied")
	}
}

func TestCreatePaymentLink(t *testing.T) {
	var gotForm map[string][]string
	var gotAuth, gotCT, gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		gotForm = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"plink_123","url":"https://buy.stripe.com/test_abc"}`)
	}))
	defer srv.Close()

	c, err := New("sk_test_key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	link, err := c.CreatePaymentLink(context.Background(), LinkInput{
		AmountCents: 12345,
		Currency:    "EUR",
		Description: "Invoice INV-7",
		CaseID:      "case_1",
		Reference:   "INV-7",
		SuccessURL:  "https://aran.example/paid",
	})
	if err != nil {
		t.Fatalf("CreatePaymentLink: %v", err)
	}
	if link.ID != "plink_123" || link.URL != "https://buy.stripe.com/test_abc" || link.AmountCents != 12345 {
		t.Fatalf("link = %+v", link)
	}
	if gotMethod != http.MethodPost || gotPath != "/v1/payment_links" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer sk_test_key" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotCT != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q", gotCT)
	}
	wantForm := map[string]string{
		"line_items[0][price_data][currency]":           "eur",
		"line_items[0][price_data][product_data][name]": "Invoice INV-7",
		"line_items[0][price_data][unit_amount]":        "12345",
		"line_items[0][quantity]":                       "1",
		"metadata[case_id]":                             "case_1",
		"metadata[reference]":                           "INV-7",
		"success_url":                                   "https://aran.example/paid",
	}
	for k, want := range wantForm {
		if got := gotForm[k]; len(got) != 1 || got[0] != want {
			t.Errorf("form[%s] = %v, want [%s]", k, got, want)
		}
	}
	if _, ok := gotForm["success_url"]; !ok {
		t.Error("success_url missing")
	}
	if len(gotForm) != len(wantForm) {
		t.Errorf("form has %d keys, want %d: %v", len(gotForm), len(wantForm), gotForm)
	}
}

func TestCreatePaymentLinkDefaults(t *testing.T) {
	var form map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.PostForm
		_, _ = io.WriteString(w, `{"id":"plink_def","url":"https://pay.example/x"}`)
	}))
	defer srv.Close()

	c, _ := New("sk_test", WithBaseURL(srv.URL))
	if _, err := c.CreatePaymentLink(context.Background(), LinkInput{AmountCents: 500}); err != nil {
		t.Fatalf("CreatePaymentLink: %v", err)
	}
	if got := form["line_items[0][price_data][currency]"]; len(got) != 1 || got[0] != "usd" {
		t.Errorf("default currency = %v", got)
	}
	if got := form["line_items[0][price_data][product_data][name]"]; len(got) != 1 || got[0] != "Invoice payment" {
		t.Errorf("default description = %v", got)
	}
	if _, ok := form["success_url"]; ok {
		t.Error("success_url should be omitted when empty")
	}
}

func TestCreatePaymentLinkRejectsNonPositiveAmount(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c, _ := New("sk_test", WithBaseURL(srv.URL))
	for _, amt := range []int64{0, -1, -100} {
		if _, err := c.CreatePaymentLink(context.Background(), LinkInput{AmountCents: amt}); err == nil {
			t.Errorf("AmountCents=%d: expected error", amt)
		}
	}
	if called {
		t.Error("HTTP request issued for invalid amount")
	}
}

func TestCreatePaymentLinkAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"No such price","type":"invalid_request_error"}}`)
	}))
	defer srv.Close()
	c, _ := New("sk_test", WithBaseURL(srv.URL))
	_, err := c.CreatePaymentLink(context.Background(), LinkInput{AmountCents: 100})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "No such price") {
		t.Fatalf("error = %q, want status and stripe message", err.Error())
	}
}

func TestCreatePaymentLinkPlainAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `oops`)
	}))
	defer srv.Close()
	c, _ := New("sk_test", WithBaseURL(srv.URL))
	_, err := c.CreatePaymentLink(context.Background(), LinkInput{AmountCents: 100})
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("error = %v, want status", err)
	}
}

func signStripe(t *testing.T, payload []byte, ts int64, secret string) string {
	t.Helper()
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(fmt.Sprintf("%d.%s", ts, payload)))
	return hex.EncodeToString(mac.Sum(nil))
}

func headerFor(payload []byte, ts int64, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(fmt.Sprintf("%d.%s", ts, payload)))
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(mac.Sum(nil)))
}

func TestParseWebhookValidSignature(t *testing.T) {
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	payload := []byte(`{"id":"evt_1","type":"checkout.session.completed","data":{"object":{"payment_status":"paid","amount_total":4200,"currency":"usd","client_reference_id":"INV-9","metadata":{"case_id":"case_7"}}}}`)
	hdr := headerFor(payload, now.Unix(), webhookSecret)
	ev, err := ParseWebhook(payload, hdr, webhookSecret, now)
	if err != nil {
		t.Fatalf("ParseWebhook: %v", err)
	}
	if ev.ID != "evt_1" || ev.Type != "checkout.session.completed" {
		t.Errorf("event identity = %+v", ev)
	}
	if !ev.Paid || ev.AmountCents != 4200 || ev.Currency != "usd" || ev.CaseID != "case_7" || ev.Reference != "INV-9" {
		t.Errorf("event fields = %+v", ev)
	}
	if !ev.At.Equal(now) {
		t.Errorf("At = %v, want %v", ev.At, now)
	}
}

func TestParseWebhookMultipleSignatures(t *testing.T) {
	now := time.Now()
	payload := []byte(`{"id":"evt_multi","type":"unknown"}`)
	hdr := fmt.Sprintf("t=%d,v1=%s,v1=%s", now.Unix(), strings.Repeat("00", 32), signStripe(t, payload, now.Unix(), webhookSecret))
	ev, err := ParseWebhook(payload, hdr, webhookSecret, now)
	if err != nil {
		t.Fatalf("ParseWebhook: %v", err)
	}
	if ev.ID != "evt_multi" {
		t.Errorf("ID = %q", ev.ID)
	}
}

func TestParseWebhookRejectsTamperedPayload(t *testing.T) {
	now := time.Now()
	payload := []byte(`{"id":"evt_1","type":"checkout.session.completed","data":{"object":{"payment_status":"paid","amount_total":100}}}`)
	hdr := headerFor(payload, now.Unix(), webhookSecret)
	tampered := []byte(strings.Replace(string(payload), `"amount_total":100`, `"amount_total":99999`, 1))
	if _, err := ParseWebhook(tampered, hdr, webhookSecret, now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("err = %v, want ErrBadSignature", err)
	}
}

func TestParseWebhookRejectsStaleTimestamp(t *testing.T) {
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	payload := []byte(`{"id":"evt_old","type":"unknown"}`)
	for _, delta := range []int64{301, -301, 3600} {
		ts := now.Unix() + delta
		hdr := headerFor(payload, ts, webhookSecret)
		if _, err := ParseWebhook(payload, hdr, webhookSecret, now); !errors.Is(err, ErrBadSignature) {
			t.Errorf("delta=%d: err = %v, want ErrBadSignature", delta, err)
		}
	}
	// Exactly on the tolerance boundary is still accepted.
	for _, delta := range []int64{300, -300} {
		ts := now.Unix() + delta
		hdr := headerFor(payload, ts, webhookSecret)
		if _, err := ParseWebhook(payload, hdr, webhookSecret, now); err != nil {
			t.Errorf("delta=%d: err = %v, want nil", delta, err)
		}
	}
}

func TestParseWebhookRejectsBadHeader(t *testing.T) {
	now := time.Now()
	payload := []byte(`{"id":"evt","type":"unknown"}`)
	cases := map[string]string{
		"empty":        "",
		"no timestamp": "v1=" + signStripe(t, payload, now.Unix(), webhookSecret),
		"no v1":        fmt.Sprintf("t=%d", now.Unix()),
		"wrong secret": headerFor(payload, now.Unix(), "whsec_other"),
		"bad hex":      fmt.Sprintf("t=%d,v1=zzzz", now.Unix()),
		"bad t":        fmt.Sprintf("t=abc,v1=%s", signStripe(t, payload, now.Unix(), webhookSecret)),
		"garbage":      "not-a-header",
	}
	for name, hdr := range cases {
		if _, err := ParseWebhook(payload, hdr, webhookSecret, now); !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: err = %v, want ErrBadSignature", name, err)
		}
	}
}

func TestParseWebhookUnknownEventType(t *testing.T) {
	now := time.Now()
	payload := []byte(`{"id":"evt_unknown","type":"customer.created","data":{"object":{"payment_status":"paid"}}}`)
	ev, err := ParseWebhook(payload, headerFor(payload, now.Unix(), webhookSecret), webhookSecret, now)
	if err != nil {
		t.Fatalf("ParseWebhook: %v", err)
	}
	if ev.ID != "evt_unknown" || ev.Type != "customer.created" || ev.Paid {
		t.Errorf("event = %+v", ev)
	}
	if !ev.At.Equal(now) {
		t.Errorf("At = %v", ev.At)
	}
}

func TestParseWebhookCheckoutCompleteVariant(t *testing.T) {
	now := time.Now()
	payload := []byte(`{"id":"evt_2","type":"checkout.session.completed","data":{"object":{"payment_status":"complete","amount_total":1500,"currency":"gbp","metadata":{"case_id":"case_9","reference":"REF-9"}}}}`)
	ev, err := ParseWebhook(payload, headerFor(payload, now.Unix(), webhookSecret), webhookSecret, now)
	if err != nil {
		t.Fatalf("ParseWebhook: %v", err)
	}
	if !ev.Paid || ev.AmountCents != 1500 || ev.Currency != "gbp" || ev.CaseID != "case_9" || ev.Reference != "REF-9" {
		t.Errorf("event = %+v", ev)
	}
}

func TestParseWebhookPaymentIntentSucceeded(t *testing.T) {
	now := time.Now()
	payload := []byte(`{"id":"evt_3","type":"payment_intent.succeeded","data":{"object":{"amount_received":2500,"amount":2400,"currency":"eur","metadata":{"case_id":"case_3","reference":"INV-3"}}}}`)
	ev, err := ParseWebhook(payload, headerFor(payload, now.Unix(), webhookSecret), webhookSecret, now)
	if err != nil {
		t.Fatalf("ParseWebhook: %v", err)
	}
	if !ev.Paid || ev.AmountCents != 2500 || ev.CaseID != "case_3" || ev.Reference != "INV-3" || ev.Currency != "eur" {
		t.Errorf("event = %+v", ev)
	}

	// Falls back to amount when amount_received is absent.
	payload2 := []byte(`{"id":"evt_4","type":"payment_intent.succeeded","data":{"object":{"amount":2400,"metadata":{"case_id":"case_4","reference":"INV-4"}}}}`)
	ev2, err := ParseWebhook(payload2, headerFor(payload2, now.Unix(), webhookSecret), webhookSecret, now)
	if err != nil {
		t.Fatalf("ParseWebhook fallback: %v", err)
	}
	if ev2.AmountCents != 2400 || !ev2.Paid {
		t.Errorf("fallback event = %+v", ev2)
	}
}

func TestParseWebhookInvalidJSON(t *testing.T) {
	now := time.Now()
	payload := []byte(`not json`)
	hdr := headerFor(payload, now.Unix(), webhookSecret)
	_, err := ParseWebhook(payload, hdr, webhookSecret, now)
	if err == nil || errors.Is(err, ErrBadSignature) {
		t.Fatalf("err = %v, want JSON decode error", err)
	}
	// Sanity check the event JSON shape used by helpers.
	var v map[string]any
	if err := json.Unmarshal([]byte(`{"id":"x"}`), &v); err != nil {
		t.Fatal(err)
	}
}
