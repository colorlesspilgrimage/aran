package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

type inviteFailingMail struct {
	err error
}

func (m inviteFailingMail) Name() string { return "invite-test" }

func (m inviteFailingMail) Send(ctx context.Context, o mail.Outbound) (mail.Sent, error) {
	return mail.Sent{}, m.err
}

func newInviteTestEnv(t *testing.T, dev bool, mt mail.Transport) *testEnv {
	t.Helper()
	fc := newFakeControl()
	var logBuf bytes.Buffer
	h, err := NewWithDeps(Config{
		DevMode:   dev,
		UIDir:     t.TempDir(),
		LogWriter: &logBuf,
		Now:       fc.now,
		BaseURL:   "http://127.0.0.1:8080",
		Mail:      mt,
	}, fc, fc)
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return &testEnv{t: t, fc: fc, h: h, log: &logBuf}
}

func inviteSessionCookie(t *testing.T, e *testEnv, owner types.User) *http.Cookie {
	t.Helper()
	raw, err := randomToken(32)
	if err != nil {
		t.Fatalf("randomToken: %v", err)
	}
	if err := e.fc.CreateSession(context.Background(), owner.ID, hashToken(raw), e.fc.now().Add(time.Hour)); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return &http.Cookie{Name: sessionCookieName, Value: raw}
}

func TestCreateInviteDevModeReturnsTokenAndSendsMail(t *testing.T) {
	fm := mail.NewFakeMail()
	e := newInviteTestEnv(t, true, fm)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := inviteSessionCookie(t, e, owner)

	rec := e.do(http.MethodPost, "/api/orgs/"+string(org.ID)+"/invites", map[string]any{
		"email": "bob@example.com", "role": "approver",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite status = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	token, _ := body["token"].(string)
	if token == "" {
		t.Fatalf("dev invite missing token: %s", rec.Body.String())
	}

	sent := fm.Sent()
	if len(sent) != 1 {
		t.Fatalf("mail sent = %d, want 1", len(sent))
	}
	msg := sent[0]
	if msg.To != "bob@example.com" {
		t.Fatalf("mail to = %q", msg.To)
	}
	wantURL := "http://127.0.0.1:8080/invite/" + token
	if !strings.Contains(msg.Body, wantURL) {
		t.Fatalf("mail body missing %q: %q", wantURL, msg.Body)
	}
	if !strings.Contains(msg.Body, "owner@example.com") || !strings.Contains(msg.Body, "Acme") {
		t.Fatalf("mail body missing inviter/org: %q", msg.Body)
	}
	if !strings.Contains(msg.Body, "7 days") {
		t.Fatalf("mail body missing expiry: %q", msg.Body)
	}
}

func TestCreateInviteNonDevSendsMailWithoutToken(t *testing.T) {
	fm := mail.NewFakeMail()
	e := newInviteTestEnv(t, false, fm)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := inviteSessionCookie(t, e, owner)

	rec := e.do(http.MethodPost, "/api/orgs/"+string(org.ID)+"/invites", map[string]any{
		"email": "bob@example.com", "role": "approver",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite status = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if _, ok := body["token"]; ok {
		t.Fatalf("non-dev invite leaked token: %s", rec.Body.String())
	}
	if len(e.fc.invites) != 1 {
		t.Fatalf("invites created = %d, want 1", len(e.fc.invites))
	}

	sent := fm.Sent()
	if len(sent) != 1 {
		t.Fatalf("mail sent = %d, want 1", len(sent))
	}
	const prefix = "http://127.0.0.1:8080/invite/"
	if !strings.Contains(sent[0].Body, prefix) {
		t.Fatalf("mail body missing accept URL prefix %q: %q", prefix, sent[0].Body)
	}
	idx := strings.Index(sent[0].Body, prefix)
	rest := sent[0].Body[idx+len(prefix):]
	token := rest
	if cut := strings.IndexAny(rest, "\r\n \t"); cut >= 0 {
		token = rest[:cut]
	}
	if token == "" {
		t.Fatalf("empty token in accept URL: %q", sent[0].Body)
	}
	if _, err := e.fc.InviteByToken(context.Background(), hashToken(token)); err != nil {
		t.Fatalf("emailed token does not match persisted invite: %v", err)
	}
}

func TestCreateInviteMailConfigMissingReturns503(t *testing.T) {
	e := newInviteTestEnv(t, false, inviteFailingMail{err: store.ErrNotFound})
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := inviteSessionCookie(t, e, owner)

	rec := e.do(http.MethodPost, "/api/orgs/"+string(org.ID)+"/invites", map[string]any{
		"email": "bob@example.com", "role": "viewer",
	}, cookie, "")
	if code := wantError(t, rec, http.StatusServiceUnavailable); code != "mail_unavailable" {
		t.Fatalf("error code = %q, want mail_unavailable", code)
	}
	if len(e.fc.invites) != 1 {
		t.Fatalf("invite was not persisted on mail failure: %d", len(e.fc.invites))
	}
	if strings.Contains(rec.Body.String(), "token") {
		t.Fatalf("error response leaked token: %s", rec.Body.String())
	}
}

func TestCreateInviteMailSendFailureReturns502(t *testing.T) {
	e := newInviteTestEnv(t, false, inviteFailingMail{err: errors.New("smtp: auth secret-password rejected")})
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := inviteSessionCookie(t, e, owner)

	rec := e.do(http.MethodPost, "/api/orgs/"+string(org.ID)+"/invites", map[string]any{
		"email": "bob@example.com", "role": "viewer",
	}, cookie, "")
	if code := wantError(t, rec, http.StatusBadGateway); code != "mail_send_failed" {
		t.Fatalf("error code = %q, want mail_send_failed", code)
	}
	if strings.Contains(rec.Body.String(), "secret-password") {
		t.Fatalf("error response leaked sender error: %s", rec.Body.String())
	}
	if len(e.fc.invites) != 1 {
		t.Fatalf("invite was not persisted on mail failure: %d", len(e.fc.invites))
	}
}
