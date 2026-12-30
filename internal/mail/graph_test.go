package mail

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func graphTestServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, Config) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	secret, _ := json.Marshal(map[string]any{
		"tenant_id":     "tenant-1",
		"client_id":     "client-1",
		"client_secret": "shh",
		"refresh_token": "refresh-1",
		"token_url":     srv.URL + "/token",
		"base_url":      srv.URL,
	})
	return srv, Config{Kind: "graph", Address: "ap@acme.test", Secret: secret}
}

func TestGraphTransportSendsDraftThenSend(t *testing.T) {
	var paths []string
	var gotToken string
	var draftBody map[string]any
	_, cfg := graphTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch {
		case r.URL.Path == "/token":
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-1" {
				t.Errorf("unexpected token form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"access_token":"at-1","expires_in":3600}`))
		case r.Method == http.MethodPost && r.URL.Path == "/me/messages":
			gotToken = r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&draftBody)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-42"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/me/messages/draft-42/send":
			w.WriteHeader(http.StatusAccepted)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	tr, err := NewTransport(cfg)
	if err != nil {
		t.Fatalf("NewTransport: %v", err)
	}
	if tr.Name() != "graph" {
		t.Errorf("Name = %q", tr.Name())
	}
	sent, err := tr.Send(context.Background(), Outbound{
		To:      "debtor@example.com",
		Subject: "Invoice INV-1 is overdue",
		Body:    "Please pay.",
		ReplyTo: "cases+tok@reply.acme.test",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if sent.MessageID != "draft-42" {
		t.Errorf("MessageID = %q, want draft-42", sent.MessageID)
	}
	if gotToken != "Bearer at-1" {
		t.Errorf("Authorization = %q", gotToken)
	}
	msg := draftBody["message"].(map[string]any)
	if msg["subject"] != "Invoice INV-1 is overdue" {
		t.Errorf("subject = %v", msg["subject"])
	}
	body := msg["body"].(map[string]any)
	if body["content"] != "Please pay." || body["contentType"] != "Text" {
		t.Errorf("body = %v", body)
	}
	to := msg["toRecipients"].([]any)
	if addr := to[0].(map[string]any)["emailAddress"].(map[string]any)["address"]; addr != "debtor@example.com" {
		t.Errorf("to = %v", addr)
	}
	rt := msg["replyTo"].([]any)
	if addr := rt[0].(map[string]any)["emailAddress"].(map[string]any)["address"]; addr != "cases+tok@reply.acme.test" {
		t.Errorf("replyTo = %v", addr)
	}
	want := []string{"POST /token", "POST /me/messages", "POST /me/messages/draft-42/send"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Errorf("paths = %v, want %v", paths, want)
	}
}

func TestGraphSourceFetchesAndParses(t *testing.T) {
	var sawFilter string
	_, cfg := graphTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"at-2","expires_in":3600}`))
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/me/mailFolders('inbox')/messages") {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sawFilter = r.URL.Query().Get("$filter")
		_, _ = w.Write([]byte(`{"value":[
			{"id":"m1","subject":"Re: INV-1","body":{"contentType":"html","content":"<p>Paid &amp; done</p>"},
			 "bodyPreview":"Paid","receivedDateTime":"2026-02-10T11:00:00Z",
			 "internetMessageId":"<m1@example.com>",
			 "from":{"emailAddress":{"address":"debtor@example.com"}},
			 "toRecipients":[{"emailAddress":{"address":"cases+tok@reply.acme.test"}}],
			 "internetMessageHeaders":[{"name":"In-Reply-To","value":"<orig@acme.test>"},{"name":"References","value":"<orig@acme.test> <m0@example.com>"}]},
			{"id":"m2","subject":"Plain","body":{"contentType":"text","content":"text body"},
			 "bodyPreview":"text","receivedDateTime":"2026-02-10T10:00:00Z",
			 "internetMessageId":"<m2@example.com>",
			 "from":{"emailAddress":{"address":"other@example.com"}},
			 "toRecipients":[]}
		]}`))
	})
	src, err := NewSource(cfg)
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	since := time.Date(2026, 2, 9, 0, 0, 0, 0, time.UTC)
	msgs, err := src.Fetch(context.Background(), since)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("len = %d, want 2", len(msgs))
	}
	if !strings.Contains(sawFilter, "2026-02-09T00:00:00Z") {
		t.Errorf("filter = %q", sawFilter)
	}
	m := msgs[0]
	if m.From != "debtor@example.com" || m.Subject != "Re: INV-1" {
		t.Errorf("msg0 = %+v", m)
	}
	if m.Body != "Paid & done" {
		t.Errorf("html body stripped = %q", m.Body)
	}
	if m.To != "cases+tok@reply.acme.test" {
		t.Errorf("to = %q", m.To)
	}
	if m.InReplyTo != "<orig@acme.test>" || len(m.References) != 2 {
		t.Errorf("threading = %q / %v", m.InReplyTo, m.References)
	}
	if !m.ReceivedAt.Equal(time.Date(2026, 2, 10, 11, 0, 0, 0, time.UTC)) {
		t.Errorf("receivedAt = %v", m.ReceivedAt)
	}
	if msgs[1].Body != "text body" || msgs[1].To != "" {
		t.Errorf("msg1 = %+v", msgs[1])
	}
}

func TestGraphApplicationAuthUsesUsersPath(t *testing.T) {
	var sawPath, sawGrant string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			sawGrant = r.Form.Get("grant_type")
			if r.Form.Get("refresh_token") != "" {
				t.Errorf("application auth sent refresh_token")
			}
			_, _ = w.Write([]byte(`{"access_token":"app-token","expires_in":3600}`))
		case "/users/ap@acme.test/messages":
			sawPath = r.URL.Path
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"d1"}`))
		case "/users/ap@acme.test/messages/d1/send":
			w.WriteHeader(http.StatusAccepted)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	secret, _ := json.Marshal(map[string]any{
		"tenant_id":     "tenant-1",
		"client_id":     "client-1",
		"client_secret": "shh",
		"token_url":     srv.URL + "/token",
		"base_url":      srv.URL,
	})
	tr, err := NewTransport(Config{Kind: "graph", Address: "ap@acme.test", Secret: secret})
	if err != nil {
		t.Fatalf("NewTransport: %v", err)
	}
	if _, err := tr.Send(context.Background(), Outbound{To: "debtor@example.com", Subject: "s", Body: "b"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if sawGrant != "client_credentials" {
		t.Errorf("grant_type = %q", sawGrant)
	}
	if sawPath == "" {
		t.Errorf("users path not called")
	}
}

func TestGraphSecretValidation(t *testing.T) {
	cases := []struct {
		name   string
		secret string
		want   string
	}{
		{"empty", "", "secret is empty"},
		{"no client id", `{"client_secret":"x"}`, "needs client_id"},
		{"no credentials", `{"client_id":"c"}`, "needs refresh_token"},
	}
	for _, tc := range cases {
		_, err := NewTransport(Config{Kind: "graph", Address: "a@b.test", Secret: json.RawMessage(tc.secret)})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}
}

func TestGraphTokenErrorSurfaces(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":"invalid_grant"}`)
	}))
	defer srv.Close()
	secret, _ := json.Marshal(map[string]any{
		"client_id":     "c",
		"refresh_token": "r",
		"token_url":     srv.URL + "/token",
		"base_url":      srv.URL,
	})
	tr, err := NewTransport(Config{Kind: "graph", Address: "a@b.test", Secret: secret})
	if err != nil {
		t.Fatalf("NewTransport: %v", err)
	}
	_, err = tr.Send(context.Background(), Outbound{To: "x@y.test", Subject: "s", Body: "b"})
	if err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("err = %v, want token endpoint error", err)
	}
}
