// Package payments integrates Stripe payment links and webhooks. It is
// optional: an org without Stripe keys simply never creates links or receives
// webhooks.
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
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNotImplemented is returned by stubs that have not been implemented yet.
var ErrNotImplemented = errors.New("payments: not implemented")

// ErrNotConfigured is returned when the client has no API key.
var ErrNotConfigured = errors.New("payments: stripe is not configured")

// ErrBadSignature is returned when a webhook signature does not verify.
var ErrBadSignature = errors.New("payments: bad webhook signature")

// stripeBaseURL is the default Stripe API origin.
const stripeBaseURL = "https://api.stripe.com"

// defaultHTTPTimeout bounds each Stripe API request.
const defaultHTTPTimeout = 15 * time.Second

// webhookTolerance is the maximum allowed clock skew for webhook signatures.
const webhookTolerance = 300 * time.Second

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
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil, ErrNotConfigured
	}
	c := &Client{
		apiKey:  key,
		baseURL: stripeBaseURL,
		http:    &http.Client{Timeout: defaultHTTPTimeout},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: defaultHTTPTimeout}
	}
	c.baseURL = strings.TrimRight(c.baseURL, "/")
	return c, nil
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
	if in.AmountCents <= 0 {
		return Link{}, fmt.Errorf("payments: amount must be positive (got %d)", in.AmountCents)
	}
	currency := strings.ToLower(strings.TrimSpace(in.Currency))
	if currency == "" {
		currency = "usd"
	}
	name := strings.TrimSpace(in.Description)
	if name == "" {
		name = "Invoice payment"
	}
	form := url.Values{}
	form.Set("line_items[0][price_data][currency]", currency)
	form.Set("line_items[0][price_data][product_data][name]", name)
	form.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(in.AmountCents, 10))
	form.Set("line_items[0][quantity]", "1")
	form.Set("metadata[case_id]", in.CaseID)
	form.Set("metadata[reference]", in.Reference)
	if in.SuccessURL != "" {
		form.Set("success_url", in.SuccessURL)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/payment_links", strings.NewReader(form.Encode()))
	if err != nil {
		return Link{}, fmt.Errorf("payments: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.http.Do(req)
	if err != nil {
		return Link{}, fmt.Errorf("payments: create payment link: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Link{}, fmt.Errorf("payments: read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &apiErr)
		if msg := strings.TrimSpace(apiErr.Error.Message); msg != "" {
			return Link{}, fmt.Errorf("payments: stripe returned %s: %s", resp.Status, msg)
		}
		return Link{}, fmt.Errorf("payments: stripe returned %s", resp.Status)
	}

	var parsed struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Link{}, fmt.Errorf("payments: decode response: %w", err)
	}
	return Link{ID: parsed.ID, URL: parsed.URL, AmountCents: in.AmountCents}, nil
}

// Invoice is an open Stripe invoice normalised for the app's CSV importer.
type Invoice struct {
	ID            string
	Number        string
	CustomerName  string
	CustomerEmail string
	AmountCents   int64
	Currency      string
	DueDate       string
	Status        string
	CreatedAt     time.Time
}

// ListOpenInvoices lists up to 100 open invoices from Stripe.
func (c *Client) ListOpenInvoices(ctx context.Context) ([]Invoice, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/invoices?status=open&limit=100", nil)
	if err != nil {
		return nil, fmt.Errorf("payments: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("payments: list invoices: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("payments: read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &apiErr)
		if msg := strings.TrimSpace(apiErr.Error.Message); msg != "" {
			return nil, fmt.Errorf("payments: stripe returned %s: %s", resp.Status, msg)
		}
		return nil, fmt.Errorf("payments: stripe returned %s", resp.Status)
	}

	var parsed struct {
		Data []struct {
			ID            string `json:"id"`
			Number        string `json:"number"`
			CustomerName  string `json:"customer_name"`
			CustomerEmail string `json:"customer_email"`
			AmountDue     int64  `json:"amount_due"`
			Currency      string `json:"currency"`
			DueDate       int64  `json:"due_date"`
			Status        string `json:"status"`
			Created       int64  `json:"created"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("payments: decode response: %w", err)
	}
	out := make([]Invoice, 0, len(parsed.Data))
	for _, raw := range parsed.Data {
		inv := Invoice{
			ID:            raw.ID,
			Number:        raw.Number,
			CustomerName:  raw.CustomerName,
			CustomerEmail: raw.CustomerEmail,
			AmountCents:   raw.AmountDue,
			Currency:      raw.Currency,
			Status:        raw.Status,
		}
		if raw.DueDate > 0 {
			inv.DueDate = time.Unix(raw.DueDate, 0).UTC().Format("2006-01-02")
		}
		if raw.Created > 0 {
			inv.CreatedAt = time.Unix(raw.Created, 0).UTC()
		}
		out = append(out, inv)
	}
	return out, nil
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

// verifySignature parses and verifies a Stripe-Signature header.
func verifySignature(payload []byte, sigHeader, secret string, now time.Time) error {
	if sigHeader == "" {
		return fmt.Errorf("%w: missing signature header", ErrBadSignature)
	}
	var (
		timestamp int64
		haveT     bool
		sigs      [][]byte
	)
	for _, part := range strings.Split(sigHeader, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch key {
		case "t":
			ts, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return fmt.Errorf("%w: invalid timestamp", ErrBadSignature)
			}
			timestamp = ts
			haveT = true
		case "v1":
			decoded, err := hex.DecodeString(value)
			if err != nil {
				continue
			}
			sigs = append(sigs, decoded)
		}
	}
	if !haveT || len(sigs) == 0 {
		return fmt.Errorf("%w: incomplete signature header", ErrBadSignature)
	}
	delta := now.Unix() - timestamp
	if delta < 0 {
		delta = -delta
	}
	if delta > int64(webhookTolerance/time.Second) {
		return fmt.Errorf("%w: timestamp outside tolerance", ErrBadSignature)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(payload)
	expected := mac.Sum(nil)
	for _, sig := range sigs {
		if hmac.Equal(expected, sig) {
			return nil
		}
	}
	return fmt.Errorf("%w: signature mismatch", ErrBadSignature)
}

// ParseWebhook verifies the Stripe-Signature header against secret and
// returns the normalised event. It accepts checkout.session.completed and
// payment_intent.succeeded; other event types return Paid=false with no error.
func ParseWebhook(payload []byte, sigHeader, secret string, now time.Time) (Event, error) {
	if err := verifySignature(payload, sigHeader, secret, now); err != nil {
		return Event{}, err
	}

	var wh struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			Object struct {
				PaymentStatus     string            `json:"payment_status"`
				AmountTotal       int64             `json:"amount_total"`
				AmountReceived    int64             `json:"amount_received"`
				Amount            int64             `json:"amount"`
				Currency          string            `json:"currency"`
				ClientReferenceID string            `json:"client_reference_id"`
				Metadata          map[string]string `json:"metadata"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &wh); err != nil {
		return Event{}, fmt.Errorf("payments: decode webhook: %w", err)
	}

	ev := Event{ID: wh.ID, Type: wh.Type, At: now}
	obj := wh.Data.Object
	switch wh.Type {
	case "checkout.session.completed":
		ev.Paid = obj.PaymentStatus == "paid" || obj.PaymentStatus == "complete"
		ev.AmountCents = obj.AmountTotal
		ev.Currency = obj.Currency
		ev.CaseID = obj.Metadata["case_id"]
		ev.Reference = obj.ClientReferenceID
		if ev.Reference == "" {
			ev.Reference = obj.Metadata["reference"]
		}
	case "payment_intent.succeeded":
		ev.Paid = true
		if obj.AmountReceived > 0 {
			ev.AmountCents = obj.AmountReceived
		} else {
			ev.AmountCents = obj.Amount
		}
		ev.Currency = obj.Currency
		ev.CaseID = obj.Metadata["case_id"]
		ev.Reference = obj.Metadata["reference"]
	}
	return ev, nil
}
