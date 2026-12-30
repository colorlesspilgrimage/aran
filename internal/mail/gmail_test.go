package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func gmailTestSecret(t *testing.T, extra map[string]any) json.RawMessage {
	t.Helper()
	sec := map[string]any{
		"access_token":  "tok1",
		"refresh_token": "ref1",
		"client_id":     "cid",
		"client_secret": "csec",
		"expiry":        time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	}
	for k, v := range extra {
		sec[k] = v
	}
	b, err := json.Marshal(sec)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gmailConfig(baseURL string, secret json.RawMessage) Config {
	return Config{
		Kind:    "gmail",
		Address: "billing@creditor.com",
		Secret:  secret,
		BaseURL: baseURL,
	}
}

func TestGmailTransportSend(t *testing.T) {
	var gotAuth string
	var gotMethod string
	var gotRaw string
	var gotRawBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/users/me/messages/send" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		var payload struct {
			Raw string `json:"raw"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		gotRaw = payload.Raw
		dec, err := base64.RawURLEncoding.DecodeString(payload.Raw)
		if err != nil {
			// Accept padded URL encoding too.
			dec, err = base64.URLEncoding.DecodeString(payload.Raw)
		}
		if err != nil {
			http.Error(w, "bad base64url: "+err.Error(), http.StatusBadRequest)
			return
		}
		gotRawBody = dec
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"gmail-id-1","threadId":"thread-1","labelIds":["SENT"]}`)
	}))
	defer srv.Close()

	tr, err := NewTransport(gmailConfig(srv.URL, gmailTestSecret(t, nil)))
	if err != nil {
		t.Fatalf("NewTransport: %v", err)
	}
	if tr.Name() != "gmail" {
		t.Fatalf("Name = %q", tr.Name())
	}
	sent, err := tr.Send(context.Background(), Outbound{
		To:      "Dana <dana@example.com>",
		Subject: "Invoice 42 reminder",
		Body:    "Please pay invoice 42 by Friday.",
		ReplyTo: "cases+abc123@mail.creditor.com",
		Headers: map[string]string{"X-Aran-Case": "case_01"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if sent.MessageID == "" || !strings.HasPrefix(sent.MessageID, "<") || !strings.Contains(sent.MessageID, "@creditor.com>") {
		t.Errorf("MessageID = %q", sent.MessageID)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotAuth != "Bearer tok1" {
		t.Errorf("Authorization = %q, want Bearer tok1", gotAuth)
	}

	msg, err := mail.ReadMessage(bytes.NewReader(gotRawBody))
	if err != nil {
		t.Fatalf("decode sent raw message: %v\n%s", err, gotRawBody)
	}
	if got := msg.Header.Get("From"); got != "billing@creditor.com" {
		t.Errorf("From = %q", got)
	}
	if got := msg.Header.Get("To"); got != "Dana <dana@example.com>" {
		t.Errorf("To = %q", got)
	}
	if got := msg.Header.Get("Reply-To"); got != "cases+abc123@mail.creditor.com" {
		t.Errorf("Reply-To = %q", got)
	}
	if got := msg.Header.Get("Message-ID"); got != sent.MessageID {
		t.Errorf("Message-ID header = %q, want %q", got, sent.MessageID)
	}
	if got := msg.Header.Get("X-Aran-Case"); got != "case_01" {
		t.Errorf("X-Aran-Case = %q", got)
	}
	decodedSubj, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("decode subject: %v", err)
	}
	if decodedSubj != "Invoice 42 reminder" {
		t.Errorf("Subject = %q", decodedSubj)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if strings.TrimSpace(string(body)) != "Please pay invoice 42 by Friday." {
		t.Errorf("Body = %q", body)
	}
	if gotRaw == "" {
		t.Error("raw payload missing")
	}
}

func TestGmailTransportSendHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"code":500,"message":"boom"}}`, http.StatusInternalServerError)
	}))
	defer srv.Close()
	tr, err := NewGmailTransport(gmailConfig(srv.URL, gmailTestSecret(t, nil)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = tr.Send(context.Background(), Outbound{To: "dana@example.com", Subject: "s", Body: "b"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("error = %v, want status 500", err)
	}
}

func TestGmailSourceFetch(t *testing.T) {
	var listAuth string
	var gotQ, gotMax string
	var m1Format, m2Format string

	plainBody1 := "Thanks, I'll pay Friday.\r\n"
	htmlBody1 := "<p>Thanks</p>"
	plainBody2 := "Second reply"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok1" {
			http.Error(w, "bad auth: "+got, http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/users/me/messages" && r.Method == http.MethodGet:
			listAuth = r.Header.Get("Authorization")
			gotQ = r.URL.Query().Get("q")
			gotMax = r.URL.Query().Get("maxResults")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"messages":[{"id":"m1","threadId":"t1"},{"id":"m2","threadId":"t2"}]}`)
		case r.URL.Path == "/users/me/messages/m1":
			m1Format = r.URL.Query().Get("format")
			w.Header().Set("Content-Type", "application/json")
			resp := map[string]any{
				"id":           "m1",
				"threadId":     "t1",
				"internalDate": "1704103200000",
				"payload": map[string]any{
					"mimeType": "multipart/alternative",
					"headers": []map[string]string{
						{"name": "From", "value": "Dana Debtor <dana@example.com>"},
						{"name": "To", "value": "Creditor Billing <cases+abc123@mail.creditor.com>"},
						{"name": "Subject", "value": "Re: Invoice 42"},
						{"name": "Message-ID", "value": "<m1@example.com>"},
						{"name": "In-Reply-To", "value": "<orig@creditor.com>"},
						{"name": "References", "value": "<orig@creditor.com> <m0@creditor.com>"},
						{"name": "Date", "value": "Mon, 01 Jan 2024 10:00:00 +0000"},
					},
					"parts": []map[string]any{
						{
							"mimeType": "text/plain",
							"body": map[string]any{
								"size": len(plainBody1),
								"data": base64.RawURLEncoding.EncodeToString([]byte(plainBody1)),
							},
						},
						{
							"mimeType": "text/html",
							"body": map[string]any{
								"size": len(htmlBody1),
								"data": base64.RawURLEncoding.EncodeToString([]byte(htmlBody1)),
							},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case r.URL.Path == "/users/me/messages/m2":
			m2Format = r.URL.Query().Get("format")
			w.Header().Set("Content-Type", "application/json")
			// Top-level text/plain with a padded base64url body, no Date header.
			resp := map[string]any{
				"id": "m2",
				"payload": map[string]any{
					"mimeType": "text/plain",
					"headers": []map[string]string{
						{"name": "From", "value": "other@example.com"},
						{"name": "To", "value": "billing@creditor.com"},
						{"name": "Subject", "value": "Unrelated"},
						{"name": "Message-ID", "value": "<m2@example.com>"},
					},
					"body": map[string]any{
						"data": base64.URLEncoding.EncodeToString([]byte(plainBody2)),
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src, err := NewSource(gmailConfig(srv.URL, gmailTestSecret(t, nil)))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	if src.Name() != "gmail" {
		t.Fatalf("Name = %q", src.Name())
	}
	since := time.Now().Add(-2 * time.Hour)
	got, err := src.Fetch(context.Background(), since)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Fetch len = %d, want 2", len(got))
	}
	if listAuth != "Bearer tok1" {
		t.Errorf("list Authorization = %q", listAuth)
	}
	if gotQ != "newer_than:1d" {
		t.Errorf("q = %q, want newer_than:1d", gotQ)
	}
	if gotMax != "50" {
		t.Errorf("maxResults = %q, want 50", gotMax)
	}
	if m1Format != "full" || m2Format != "full" {
		t.Errorf("format = %q/%q, want full", m1Format, m2Format)
	}

	m1 := got[0]
	if m1.From != "Dana Debtor <dana@example.com>" {
		t.Errorf("From = %q", m1.From)
	}
	if m1.To != "Creditor Billing <cases+abc123@mail.creditor.com>" {
		t.Errorf("To = %q", m1.To)
	}
	if m1.Subject != "Re: Invoice 42" {
		t.Errorf("Subject = %q", m1.Subject)
	}
	if m1.MessageID != "<m1@example.com>" {
		t.Errorf("MessageID = %q", m1.MessageID)
	}
	if m1.InReplyTo != "<orig@creditor.com>" {
		t.Errorf("InReplyTo = %q", m1.InReplyTo)
	}
	if len(m1.References) != 2 || m1.References[0] != "<orig@creditor.com>" || m1.References[1] != "<m0@creditor.com>" {
		t.Errorf("References = %v", m1.References)
	}
	if m1.Body != plainBody1 {
		t.Errorf("Body = %q, want %q", m1.Body, plainBody1)
	}
	wantTime := time.UnixMilli(1704103200000).UTC()
	if !m1.ReceivedAt.Equal(wantTime) {
		t.Errorf("ReceivedAt = %v, want %v", m1.ReceivedAt, wantTime)
	}
	// The reply token in To should match the case.
	if got := MatchInbound(m1, "abc123", nil); got != MatchReplyToken {
		t.Errorf("MatchInbound = %q, want reply_token", got)
	}

	m2 := got[1]
	if m2.Body != plainBody2 {
		t.Errorf("m2 Body = %q, want %q", m2.Body, plainBody2)
	}
	if m2.Subject != "Unrelated" || m2.MessageID != "<m2@example.com>" {
		t.Errorf("m2 = %+v", m2)
	}
	if m2.ReceivedAt.IsZero() {
		t.Errorf("m2 ReceivedAt is zero")
	}
}

func TestGmailSourcePaginates(t *testing.T) {
	var pages int
	var pageTokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/me/messages":
			pages++
			pageTokens = append(pageTokens, r.URL.Query().Get("pageToken"))
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("pageToken") == "" {
				_, _ = io.WriteString(w, `{"messages":[{"id":"m1"}],"nextPageToken":"p2"}`)
			} else {
				_, _ = io.WriteString(w, `{"messages":[{"id":"m2"}]}`)
			}
		case "/users/me/messages/m1":
			_, _ = io.WriteString(w, `{"id":"m1","payload":{"mimeType":"text/plain","headers":[{"name":"Subject","value":"one"}],"body":{"data":"`+base64.RawURLEncoding.EncodeToString([]byte("one"))+`"}}}`)
		case "/users/me/messages/m2":
			_, _ = io.WriteString(w, `{"id":"m2","payload":{"mimeType":"text/plain","headers":[{"name":"Subject","value":"two"}],"body":{"data":"`+base64.RawURLEncoding.EncodeToString([]byte("two"))+`"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src, err := NewGmailSource(gmailConfig(srv.URL, gmailTestSecret(t, nil)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := src.Fetch(context.Background(), time.Time{})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if pages != 2 {
		t.Errorf("pages = %d, want 2", pages)
	}
	if len(pageTokens) != 2 || pageTokens[0] != "" || pageTokens[1] != "p2" {
		t.Errorf("pageTokens = %v", pageTokens)
	}
	if got[0].Subject != "one" || got[1].Subject != "two" {
		t.Errorf("subjects = %q, %q", got[0].Subject, got[1].Subject)
	}
}

func TestGmailRefreshesExpiredToken(t *testing.T) {
	var tokenCalls atomic.Int32
	var tokenForm url.Values
	var tokenAuthBasic string
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		_ = r.ParseForm()
		tokenForm = r.PostForm
		tokenAuthBasic = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"fresh-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenSrv.Close()

	var apiAuths []string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiAuths = append(apiAuths, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"sent-1","threadId":"t1"}`)
	}))
	defer apiSrv.Close()

	secret := gmailTestSecret(t, map[string]any{
		"access_token":  "stale-token",
		"refresh_token": "ref1",
		"client_id":     "cid",
		"client_secret": "csec",
		"expiry":        time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		"token_url":     tokenSrv.URL,
	})
	tr, err := NewGmailTransport(gmailConfig(apiSrv.URL, secret))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := tr.Send(context.Background(), Outbound{To: "dana@example.com", Subject: fmt.Sprintf("s%d", i), Body: "b"}); err != nil {
			t.Fatalf("Send %d: %v", i, err)
		}
	}
	if n := tokenCalls.Load(); n != 1 {
		t.Errorf("token endpoint calls = %d, want 1 (cached after refresh)", n)
	}
	if tokenForm.Get("grant_type") != "refresh_token" {
		t.Errorf("grant_type = %q", tokenForm.Get("grant_type"))
	}
	if tokenForm.Get("refresh_token") != "ref1" {
		t.Errorf("refresh_token = %q", tokenForm.Get("refresh_token"))
	}
	if tokenForm.Get("client_id") != "cid" || tokenForm.Get("client_secret") != "csec" {
		// oauth2 may send client credentials via HTTP Basic auth instead.
		u, p, ok := basicAuth(tokenAuthBasic)
		if !ok || u != "cid" || p != "csec" {
			t.Errorf("client creds not sent: form=%v auth=%q", tokenForm, tokenAuthBasic)
		}
	}
	if len(apiAuths) != 2 || apiAuths[0] != "Bearer fresh-token" || apiAuths[1] != "Bearer fresh-token" {
		t.Errorf("api auths = %v", apiAuths)
	}
}

func TestGmailSecretValidation(t *testing.T) {
	if _, err := NewGmailTransport(Config{Kind: "gmail", Address: "billing@creditor.com"}); err == nil {
		t.Error("expected error for empty secret")
	}
	if _, err := NewGmailTransport(Config{Kind: "gmail", Address: "billing@creditor.com", Secret: json.RawMessage(`{}`)}); err == nil {
		t.Error("expected error for secret with no tokens")
	}
	if _, err := NewGmailSource(Config{Kind: "gmail", Address: "not-an-address", Secret: gmailTestSecret(t, nil)}); err == nil {
		t.Error("expected error for invalid address")
	}
	if _, err := NewGmailTransport(Config{Kind: "gmail", Address: "", Secret: gmailTestSecret(t, nil)}); err == nil {
		t.Error("expected error for empty address")
	}
	if _, err := NewGmailTransport(Config{Kind: "gmail", Address: "billing@creditor.com", Secret: json.RawMessage(`{bad`)}); err == nil {
		t.Error("expected error for invalid secret JSON")
	}
	// Expired without refresh token should fail at send, not construction.
	expired := gmailTestSecret(t, map[string]any{
		"access_token": "old",
		"expiry":       time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
	})
	tr, err := NewGmailTransport(gmailConfig("http://127.0.0.1:1", expired))
	if err != nil {
		t.Fatalf("construction should succeed: %v", err)
	}
	if _, err := tr.Send(context.Background(), Outbound{To: "dana@example.com", Subject: "s", Body: "b"}); err == nil {
		t.Error("expected error for expired token without refresh_token")
	}
}

func TestFlexibleTimeUnmarshal(t *testing.T) {
	cases := []struct {
		in   string
		want time.Time
	}{
		{`"2024-01-02T03:04:05Z"`, time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)},
		{`"2024-01-02T03:04:05+02:00"`, time.Date(2024, 1, 2, 1, 4, 5, 0, time.UTC)},
		{`1704164645`, time.Unix(1704164645, 0).UTC()},
		{`null`, time.Time{}},
		{`""`, time.Time{}},
		{`0`, time.Time{}},
	}
	for _, tc := range cases {
		var ft flexibleTime
		if err := json.Unmarshal([]byte(tc.in), &ft); err != nil {
			t.Errorf("Unmarshal(%s): %v", tc.in, err)
			continue
		}
		if !ft.Time.Equal(tc.want) {
			t.Errorf("Unmarshal(%s) = %v, want %v", tc.in, ft.Time, tc.want)
		}
	}
	var ft flexibleTime
	if err := json.Unmarshal([]byte(`"not-a-time"`), &ft); err == nil {
		t.Error("expected error for invalid time string")
	}
	if err := json.Unmarshal([]byte(`"2024-01-02T03:04:05+02:00"`), &ft); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}
