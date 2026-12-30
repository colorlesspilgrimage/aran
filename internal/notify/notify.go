// Package notify builds signed, expiring action links for approvals and
// composes the plain-text approval notification email. It performs no I/O.
package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// ErrNotImplemented is returned by stubs that have not been implemented yet.
var ErrNotImplemented = errors.New("notify: not implemented")

// ErrBadToken is returned by Verify when a token is malformed, tampered with,
// or expired.
var ErrBadToken = errors.New("notify: invalid or expired token")

// Decisions carried by a signed link.
const (
	DecisionApprove = "approved"
	DecisionRefuse  = "refused"
)

// minSecretLen is the shortest accepted signing secret, in bytes.
const minSecretLen = 16

// Action is the verified content of a signed approval link.
type Action struct {
	ApprovalID types.ID
	Decision   string
	ExpiresAt  time.Time
}

// Signer signs and verifies approval action tokens with HMAC-SHA256.
type Signer struct {
	key []byte
}

// NewSigner returns a Signer using secret (at least 16 bytes). The secret is
// typically derived from the deployment's master key.
func NewSigner(secret []byte) (*Signer, error) {
	if len(secret) < minSecretLen {
		return nil, fmt.Errorf("notify: signing secret must be at least %d bytes", minSecretLen)
	}
	key := make([]byte, len(secret))
	copy(key, secret)
	return &Signer{key: key}, nil
}

// validDecision reports whether d is one of the supported decisions.
func validDecision(d string) bool {
	return d == DecisionApprove || d == DecisionRefuse
}

// signingInput builds the string that is HMACed for a token.
func signingInput(approvalID types.ID, decision string, exp int64) string {
	return fmt.Sprintf("v1.%s.%s.%d", approvalID, decision, exp)
}

// sign computes the raw URL-safe base64 signature for the signing input.
func (s *Signer) sign(input string) string {
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte(input))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Sign returns an opaque URL-safe token binding approvalID, decision and exp.
func (s *Signer) Sign(approvalID types.ID, decision string, exp time.Time) string {
	if s == nil || !validDecision(decision) {
		return ""
	}
	input := signingInput(approvalID, decision, exp.Unix())
	return input + "." + s.sign(input)
}

// Verify checks token's signature and expiry against now.
func (s *Signer) Verify(token string, now time.Time) (Action, error) {
	fail := func(reason string) (Action, error) {
		return Action{}, fmt.Errorf("%w: %s", ErrBadToken, reason)
	}
	if s == nil {
		return fail("nil signer")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 5 {
		return fail("malformed token")
	}
	if parts[0] != "v1" {
		return fail("unsupported version")
	}
	approvalID := types.ID(parts[1])
	if approvalID == "" {
		return fail("missing approval id")
	}
	decision := parts[2]
	if !validDecision(decision) {
		return fail("invalid decision")
	}
	exp, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return fail("invalid expiry")
	}
	expectedMAC, err := base64.RawURLEncoding.DecodeString(s.sign(signingInput(approvalID, decision, exp)))
	if err != nil {
		return fail("invalid signature encoding")
	}
	gotMAC, err := base64.RawURLEncoding.DecodeString(parts[4])
	if err != nil {
		return fail("invalid signature encoding")
	}
	if !hmac.Equal(expectedMAC, gotMAC) {
		return fail("signature mismatch")
	}
	if exp <= now.Unix() {
		return fail("token expired")
	}
	return Action{
		ApprovalID: approvalID,
		Decision:   decision,
		ExpiresAt:  time.Unix(exp, 0).UTC(),
	}, nil
}

// Links returns the absolute approve and refuse URLs for an approval, valid
// until now+ttl. baseURL is the deployment origin, e.g. "https://aran.example".
func Links(baseURL string, s *Signer, approvalID types.ID, now time.Time, ttl time.Duration) (approveURL, refuseURL string) {
	base := strings.TrimRight(baseURL, "/")
	exp := now.Add(ttl)
	link := func(decision string) string {
		token := s.Sign(approvalID, decision, exp)
		return base + "/api/approvals/act?token=" + url.QueryEscape(token)
	}
	return link(DecisionApprove), link(DecisionRefuse)
}

// ComposeEmail returns the plain-text subject and body for an approval
// notification. caseRef is a human reference such as the invoice number.
func ComposeEmail(a types.Approval, caseRef, approveURL, refuseURL string) (subject, body string) {
	ref := strings.TrimSpace(caseRef)
	if ref == "" {
		ref = string(a.ID)
	}
	subject = "Approval needed: " + a.Kind + " for " + ref

	var b strings.Builder
	fmt.Fprintf(&b, "An approval is needed for case %s.\n\n", ref)
	fmt.Fprintf(&b, "Approval ID: %s\n", a.ID)
	fmt.Fprintf(&b, "Kind: %s\n", a.Kind)
	if strings.TrimSpace(a.Recommendation) != "" {
		fmt.Fprintf(&b, "Recommendation: %s\n", a.Recommendation)
	}
	b.WriteString("\nApprove:\n")
	b.WriteString(approveURL)
	b.WriteString("\n\nRefuse:\n")
	b.WriteString(refuseURL)
	b.WriteString("\n\nThese links expire after a short time. If you ignore this email, the case will remain unchanged.\n")
	return subject, b.String()
}
