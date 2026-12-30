// Package notify builds signed, expiring action links for approvals and
// composes the plain-text approval notification email. It performs no I/O.
package notify

import (
	"errors"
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
	return nil, ErrNotImplemented
}

// Sign returns an opaque URL-safe token binding approvalID, decision and exp.
func (s *Signer) Sign(approvalID types.ID, decision string, exp time.Time) string {
	return ""
}

// Verify checks token's signature and expiry against now.
func (s *Signer) Verify(token string, now time.Time) (Action, error) {
	return Action{}, ErrNotImplemented
}

// Links returns the absolute approve and refuse URLs for an approval, valid
// until now+ttl. baseURL is the deployment origin, e.g. "https://aran.example".
func Links(baseURL string, s *Signer, approvalID types.ID, now time.Time, ttl time.Duration) (approveURL, refuseURL string) {
	return "", ""
}

// ComposeEmail returns the plain-text subject and body for an approval
// notification. caseRef is a human reference such as the invoice number.
func ComposeEmail(a types.Approval, caseRef, approveURL, refuseURL string) (subject, body string) {
	return "", ""
}
