// Package mail implements aran's outbound and inbound mail adapters:
// reply-token addressing, RFC 5322 message building, inbound threading
// matching, and the fake, SMTP and Gmail (REST + OAuth2) transports.
package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
)

// ErrNotSupported is returned when a mailbox kind has no adapter in this build.
var ErrNotSupported = errors.New("mail: provider not supported")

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

// Config describes one org mailbox. Kind is one of: gmail, graph, smtp, fake.
type Config struct {
	Kind     string          `json:"kind"`
	Address  string          `json:"address"`
	Secret   json.RawMessage `json:"secret,omitempty"`
	ClientID string          `json:"client_id,omitempty"`
	// BaseURL overrides the provider REST base URL (used by tests).
	BaseURL string `json:"base_url,omitempty"`
}

// NewTransport builds the outbound Transport for a mailbox config.
func NewTransport(cfg Config) (Transport, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Kind)) {
	case "fake":
		return NewFakeMail(), nil
	case "smtp":
		return NewSMTPTransport(cfg)
	case "gmail":
		return NewGmailTransport(cfg)
	case "graph":
		return nil, fmt.Errorf("%w: %q", ErrNotSupported, cfg.Kind)
	default:
		return nil, fmt.Errorf("%w: unknown kind %q", ErrNotSupported, cfg.Kind)
	}
}

// NewSource builds the inbound Source for a mailbox config.
func NewSource(cfg Config) (Source, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Kind)) {
	case "fake":
		return NewFakeMail(), nil
	case "gmail":
		return NewGmailSource(cfg)
	case "smtp":
		return nil, fmt.Errorf("%w: smtp inbound (IMAP) is not implemented", ErrNotSupported)
	case "graph":
		return nil, fmt.Errorf("%w: %q", ErrNotSupported, cfg.Kind)
	default:
		return nil, fmt.Errorf("%w: unknown kind %q", ErrNotSupported, cfg.Kind)
	}
}

const replyTokenPrefix = "cases+"

// ReplyAddress builds the per-case Reply-To address: "cases+<token>@<domain>".
func ReplyAddress(caseToken, domain string) string {
	tok := strings.TrimSpace(caseToken)
	dom := strings.TrimPrefix(strings.TrimSpace(domain), "@")
	if tok == "" || dom == "" {
		return ""
	}
	return replyTokenPrefix + tok + "@" + dom
}

// ParseReplyToken extracts the case token from a "cases+<token>@..." address,
// or "" when the address does not carry a reply token. The local-part prefix
// and token are matched case-insensitively and the token is returned
// lower-cased (tokens are lowercase base32 ids).
func ParseReplyToken(address string) string {
	local, ok := localPart(address)
	if !ok {
		return ""
	}
	if len(local) <= len(replyTokenPrefix) || !strings.EqualFold(local[:len(replyTokenPrefix)], replyTokenPrefix) {
		return ""
	}
	tok := strings.TrimSpace(local[len(replyTokenPrefix):])
	if tok == "" {
		return ""
	}
	return strings.ToLower(tok)
}

// localPart returns the local part of a bare or display-name address.
func localPart(address string) (string, bool) {
	addr := strings.TrimSpace(address)
	if addr == "" {
		return "", false
	}
	if a, err := mail.ParseAddress(addr); err == nil {
		addr = a.Address
	} else if i := strings.LastIndex(addr, "<"); i >= 0 {
		if j := strings.Index(addr[i:], ">"); j > 1 {
			addr = strings.TrimSpace(addr[i+1 : i+j])
		}
	}
	addr = strings.TrimPrefix(addr, "mailto:")
	addr = strings.Trim(addr, "<>\"")
	at := strings.LastIndex(addr, "@")
	if at <= 0 || at == len(addr)-1 {
		return "", false
	}
	return addr[:at], true
}

// splitAddressList parses a comma-separated address header into individual
// address strings, tolerating display names and malformed input.
func splitAddressList(header string) []string {
	header = strings.TrimSpace(header)
	if header == "" {
		return nil
	}
	if list, err := mail.ParseAddressList(header); err == nil && len(list) > 0 {
		out := make([]string, 0, len(list))
		for _, a := range list {
			out = append(out, a.Address)
		}
		return out
	}
	parts := strings.Split(header, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// extractAddress normalises a single From/contact value to a bare address.
func extractAddress(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if a, err := mail.ParseAddress(value); err == nil {
		return strings.ToLower(strings.TrimSpace(a.Address))
	}
	if i := strings.LastIndex(value, "<"); i >= 0 {
		if j := strings.Index(value[i:], ">"); j > 1 {
			return strings.ToLower(strings.TrimSpace(value[i+1 : i+j]))
		}
	}
	return strings.ToLower(strings.Trim(value, "<>\" "))
}
