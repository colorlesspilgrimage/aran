package notify

import (
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

const testSecret = "0123456789abcdef-approval-signing"

func newTestSigner(t *testing.T, secret string) *Signer {
	t.Helper()
	s, err := NewSigner([]byte(secret))
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	return s
}

func TestNewSignerRejectsShortSecret(t *testing.T) {
	for _, secret := range [][]byte{nil, {}, []byte("short"), []byte("0123456789abcde")} {
		if _, err := NewSigner(secret); err == nil {
			t.Fatalf("NewSigner(%q) succeeded, want error", secret)
		}
	}
	if _, err := NewSigner([]byte("0123456789abcdef")); err != nil {
		t.Fatalf("NewSigner with 16 bytes: %v", err)
	}
}

func TestNewSignerCopiesSecret(t *testing.T) {
	secret := []byte("0123456789abcdef-approval-signing")
	original := append([]byte(nil), secret...)
	s, err := NewSigner(secret)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	for i := range secret {
		secret[i] ^= 0xff
	}
	token := s.Sign("apr_abc", DecisionApprove, time.Now().Add(time.Hour))
	if token == "" {
		t.Fatal("Sign returned empty token")
	}
	// A signer built from the original secret must accept the token, proving
	// the first signer kept its own copy.
	s2, err := NewSigner(original)
	if err != nil {
		t.Fatalf("NewSigner(original): %v", err)
	}
	if _, err := s2.Verify(token, time.Now()); err != nil {
		t.Fatalf("Verify with original secret: %v", err)
	}
}

func TestSignVerifyRoundTrip(t *testing.T) {
	s := newTestSigner(t, testSecret)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	exp := now.Add(2 * time.Hour)

	for _, decision := range []string{DecisionApprove, DecisionRefuse} {
		token := s.Sign("apr_xyz", decision, exp)
		parts := strings.Split(token, ".")
		if len(parts) != 5 {
			t.Fatalf("token %q has %d parts, want 5", token, len(parts))
		}
		if parts[0] != "v1" || parts[1] != "apr_xyz" || parts[2] != decision {
			t.Fatalf("token prefix = %v", parts[:3])
		}
		if parts[3] != strconv.FormatInt(exp.Unix(), 10) {
			t.Fatalf("token exp = %q, want %d", parts[3], exp.Unix())
		}
		if _, err := base64.RawURLEncoding.DecodeString(parts[4]); err != nil {
			t.Fatalf("signature not raw URL base64: %v", err)
		}
		got, err := s.Verify(token, now)
		if err != nil {
			t.Fatalf("Verify(%s): %v", decision, err)
		}
		if got.ApprovalID != "apr_xyz" {
			t.Errorf("ApprovalID = %q, want apr_xyz", got.ApprovalID)
		}
		if got.Decision != decision {
			t.Errorf("Decision = %q, want %q", got.Decision, decision)
		}
		if !got.ExpiresAt.Equal(exp) || got.ExpiresAt.UTC() != got.ExpiresAt || got.ExpiresAt.Location() != time.UTC {
			t.Errorf("ExpiresAt = %v, want UTC %v", got.ExpiresAt, exp)
		}
	}
}

func TestSignRejectsUnknownDecision(t *testing.T) {
	s := newTestSigner(t, testSecret)
	if tok := s.Sign("apr_1", "maybe", time.Now().Add(time.Hour)); tok != "" {
		t.Fatalf("Sign with invalid decision = %q, want empty", tok)
	}
}

func TestVerifyRejectsTamperedToken(t *testing.T) {
	s := newTestSigner(t, testSecret)
	now := time.Now()
	exp := now.Add(time.Hour)
	token := s.Sign("apr_1", DecisionApprove, exp)
	parts := strings.Split(token, ".")

	cases := map[string]string{
		"changed decision": strings.Join([]string{parts[0], parts[1], DecisionRefuse, parts[3], parts[4]}, "."),
		"changed approval": strings.Join([]string{parts[0], "apr_2", parts[2], parts[3], parts[4]}, "."),
		"changed expiry":   strings.Join([]string{parts[0], parts[1], parts[2], "9999999999", parts[4]}, "."),
		"changed sig":      strings.Join([]string{parts[0], parts[1], parts[2], parts[3], parts[4] + "AA"}, "."),
		"bad version":      strings.Join([]string{"v2", parts[1], parts[2], parts[3], parts[4]}, "."),
		"too few parts":    strings.Join(parts[:4], "."),
		"too many parts":   token + ".extra",
		"invalid decision": strings.Join([]string{parts[0], parts[1], "maybe", parts[3], parts[4]}, "."),
		"bad expiry":       strings.Join([]string{parts[0], parts[1], parts[2], "notanint", parts[4]}, "."),
		"bad sig encoding": strings.Join([]string{parts[0], parts[1], parts[2], parts[3], "!!!"}, "."),
		"empty":            "",
	}
	for name, bad := range cases {
		if _, err := s.Verify(bad, now); !errors.Is(err, ErrBadToken) {
			t.Errorf("%s: err = %v, want ErrBadToken", name, err)
		}
	}
}

func TestVerifyRejectsWrongDecision(t *testing.T) {
	s := newTestSigner(t, testSecret)
	now := time.Now()
	token := s.Sign("apr_1", DecisionApprove, now.Add(time.Hour))
	got, err := s.Verify(token, now)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got.Decision == DecisionRefuse || got.Decision != DecisionApprove {
		t.Fatalf("Decision = %q, want %q", got.Decision, DecisionApprove)
	}
}

func TestVerifyRejectsExpiredToken(t *testing.T) {
	s := newTestSigner(t, testSecret)
	now := time.Now()
	exp := now.Add(time.Minute)
	token := s.Sign("apr_1", DecisionApprove, exp)
	if _, err := s.Verify(token, now); err != nil {
		t.Fatalf("Verify before expiry: %v", err)
	}
	if _, err := s.Verify(token, exp); !errors.Is(err, ErrBadToken) {
		t.Fatalf("Verify at expiry: err = %v, want ErrBadToken", err)
	}
	if _, err := s.Verify(token, exp.Add(time.Second)); !errors.Is(err, ErrBadToken) {
		t.Fatalf("Verify after expiry: err = %v, want ErrBadToken", err)
	}
}

func TestVerifyRejectsWrongKey(t *testing.T) {
	s1 := newTestSigner(t, "aaaaaaaaaaaaaaaaaaaaaaaa")
	s2 := newTestSigner(t, "bbbbbbbbbbbbbbbbbbbbbbbb")
	now := time.Now()
	token := s1.Sign("apr_1", DecisionRefuse, now.Add(time.Hour))
	if _, err := s2.Verify(token, now); !errors.Is(err, ErrBadToken) {
		t.Fatalf("Verify with wrong key: err = %v, want ErrBadToken", err)
	}
}

func TestLinks(t *testing.T) {
	s := newTestSigner(t, testSecret)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ttl := 30 * time.Minute

	for _, base := range []string{"https://aran.example", "https://aran.example/"} {
		approve, refuse := Links(base, s, "apr_42", now, ttl)
		for _, tc := range []struct {
			raw      string
			decision string
		}{
			{approve, DecisionApprove},
			{refuse, DecisionRefuse},
		} {
			if !strings.HasPrefix(tc.raw, "https://aran.example/api/approvals/act?token=") {
				t.Fatalf("link %q has unexpected prefix", tc.raw)
			}
			u, err := url.Parse(tc.raw)
			if err != nil {
				t.Fatalf("parse link: %v", err)
			}
			if strings.Contains(u.RawQuery, " ") {
				t.Fatalf("query not escaped: %q", u.RawQuery)
			}
			token := u.Query().Get("token")
			if token == "" {
				t.Fatal("empty token in link")
			}
			got, err := s.Verify(token, now)
			if err != nil {
				t.Fatalf("verify %s link: %v", tc.decision, err)
			}
			if got.Decision != tc.decision || got.ApprovalID != "apr_42" {
				t.Errorf("verified = %+v, want decision %q apr_42", got, tc.decision)
			}
			if !got.ExpiresAt.Equal(now.Add(ttl)) {
				t.Errorf("exp = %v, want %v", got.ExpiresAt, now.Add(ttl))
			}
		}
	}
}

func TestComposeEmail(t *testing.T) {
	a := types.Approval{
		ID:             "apr_123",
		Kind:           "invoice_send",
		Recommendation: "Send invoice INV-7 to the client today.",
	}
	subject, body := ComposeEmail(a, "INV-7", "https://aran.example/approve", "https://aran.example/refuse")

	if subject != "Approval needed: invoice_send for INV-7" {
		t.Fatalf("subject = %q", subject)
	}
	for _, want := range []string{
		"https://aran.example/approve",
		"https://aran.example/refuse",
		a.Recommendation,
		string(a.ID),
		a.Kind,
		"INV-7",
		"expire",
		"unchanged",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<") || strings.Contains(body, ">") {
		t.Errorf("body appears to contain HTML:\n%s", body)
	}
	if lines := strings.Split(strings.TrimRight(body, "\n"), "\n"); len(lines) > 15 {
		t.Errorf("body has %d lines, want <= 15", len(lines))
	}

	// Empty case reference falls back to the approval id.
	a2 := types.Approval{ID: "apr_999", Kind: "payout"}
	subject2, _ := ComposeEmail(a2, "", "https://a/yes", "https://a/no")
	if subject2 != "Approval needed: payout for apr_999" {
		t.Fatalf("fallback subject = %q", subject2)
	}
}
