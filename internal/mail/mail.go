package mail

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var ErrNotImplemented = errors.New("mail: not implemented")

type Outbound struct {
	To      string
	Subject string
	Body    string
	ReplyTo string
	Headers map[string]string
}

type Sent struct {
	MessageID string
}

// Transport sends mail from the org's own mailbox.
type Transport interface {
	Name() string
	Send(ctx context.Context, m Outbound) (Sent, error)
}

type Inbound struct {
	From       string
	To         string
	Subject    string
	Body       string
	MessageID  string
	InReplyTo  string
	References []string
	ReceivedAt time.Time
}

// Source fetches mail received since a time.
type Source interface {
	Name() string
	Fetch(ctx context.Context, since time.Time) ([]Inbound, error)
}

// Config describes one org mailbox. Kind is one of: gmail, graph, smtp.
type Config struct {
	Kind     string          `json:"kind"`
	Address  string          `json:"address"`
	Secret   json.RawMessage `json:"secret,omitempty"`
	ClientID string          `json:"client_id,omitempty"`
}

func NewTransport(cfg Config) (Transport, error) { return nil, ErrNotImplemented }
func NewSource(cfg Config) (Source, error)       { return nil, ErrNotImplemented }

// ReplyAddress builds the per-case Reply-To address: "cases+<token>@<domain>".
func ReplyAddress(caseToken, domain string) string { return "" }

// ParseReplyToken extracts the case token from a "cases+<token>@..." address, or "".
func ParseReplyToken(address string) string { return "" }
