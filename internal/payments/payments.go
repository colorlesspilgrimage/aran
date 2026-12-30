// Package payments integrates Stripe payment links and webhooks. It is
// optional: an org without Stripe keys simply never creates links or receives
// webhooks.
package payments

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// ErrNotImplemented is returned by stubs that have not been implemented yet.
var ErrNotImplemented = errors.New("payments: not implemented")

// ErrNotConfigured is returned when the client has no API key.
var ErrNotConfigured = errors.New("payments: stripe is not configured")

// ErrBadSignature is returned when a webhook signature does not verify.
var ErrBadSignature = errors.New("payments: bad webhook signature")

// Client is a minimal Stripe API client.
type Client struct {
	apiKey  string
	baseURL string
	http    *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the Stripe API base URL (used in tests).
func WithBaseURL(u string) Option { return func(c *Client) { c.baseURL = u } }

// WithHTTPClient overrides the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }

// New builds a Client for the given Stripe secret key.
func New(apiKey string, opts ...Option) (*Client, error) {
	return nil, ErrNotImplemented
}

// LinkInput describes a payment link to create.
type LinkInput struct {
	AmountCents int64
	Currency    string
	Description string
	CaseID      string
	Reference   string
	SuccessURL  string
}

// Link is a created Stripe payment link.
type Link struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	AmountCents int64  `json:"amount_cents"`
}

// CreatePaymentLink creates a hosted Stripe payment link for one invoice
// amount, carrying case_id in metadata so the webhook can close the case.
func (c *Client) CreatePaymentLink(ctx context.Context, in LinkInput) (Link, error) {
	return Link{}, ErrNotImplemented
}

// Event is the normalised subset of a Stripe webhook the app cares about.
type Event struct {
	ID          string
	Type        string
	Paid        bool
	AmountCents int64
	Currency    string
	CaseID      string
	Reference   string
	At          time.Time
}

// ParseWebhook verifies the Stripe-Signature header against secret and
// returns the normalised event. It accepts checkout.session.completed and
// payment_intent.succeeded; other event types return Paid=false with no error.
func ParseWebhook(payload []byte, sigHeader, secret string, now time.Time) (Event, error) {
	return Event{}, ErrNotImplemented
}
