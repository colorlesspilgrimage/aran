package mail

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// smtpSecret is the JSON stored in Config.Secret for kind "smtp".
type smtpSecret struct {
	Host     string  `json:"host"`
	Port     flexInt `json:"port"`
	Username string  `json:"username"`
	Password string  `json:"password"`
	From     string  `json:"from"`
}

// flexInt accepts a JSON number or numeric string.
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == `""` {
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		u, err := strconv.Unquote(s)
		if err != nil {
			return err
		}
		s = strings.TrimSpace(u)
		if s == "" {
			return nil
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("mail: invalid integer %s", string(b))
	}
	*f = flexInt(n)
	return nil
}

// SMTPTransport sends mail over SMTP submission with optional PLAIN auth and
// STARTTLS when the server advertises it.
type SMTPTransport struct {
	host     string
	addr     string
	from     string
	username string
	password string
}

var _ Transport = (*SMTPTransport)(nil)

// NewSMTPTransport builds an SMTP transport from Config. Config.Secret is
// JSON: {"host","port","username","password","from"}.
func NewSMTPTransport(cfg Config) (*SMTPTransport, error) {
	if len(cfg.Secret) == 0 || strings.TrimSpace(string(cfg.Secret)) == "null" {
		return nil, errors.New("smtp: config secret is empty")
	}
	var sec smtpSecret
	if err := json.Unmarshal(cfg.Secret, &sec); err != nil {
		return nil, fmt.Errorf("smtp: decode secret: %w", err)
	}
	host := strings.TrimSpace(sec.Host)
	if host == "" {
		return nil, errors.New("smtp: secret.host is required")
	}
	port := int(sec.Port)
	if port == 0 {
		port = 587
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("smtp: invalid port %d", port)
	}
	from := strings.TrimSpace(sec.From)
	if from == "" {
		from = strings.TrimSpace(cfg.Address)
	}
	if from == "" {
		return nil, errors.New("smtp: from address is required (secret.from or config.address)")
	}
	if _, err := mail.ParseAddress(from); err != nil {
		return nil, fmt.Errorf("smtp: invalid from address %q: %w", from, err)
	}
	return &SMTPTransport{
		host:     host,
		addr:     net.JoinHostPort(host, strconv.Itoa(port)),
		from:     from,
		username: sec.Username,
		password: sec.Password,
	}, nil
}

func (t *SMTPTransport) Name() string { return "smtp" }

// Send builds the RFC 5322 message and submits it over SMTP.
func (t *SMTPTransport) Send(ctx context.Context, m Outbound) (Sent, error) {
	if err := ctx.Err(); err != nil {
		return Sent{}, err
	}
	if strings.TrimSpace(m.To) == "" {
		return Sent{}, errors.New("smtp: empty To address")
	}
	messageID := generateMessageID(t.from)
	raw, err := BuildMessage(m, t.from, messageID, "", nil)
	if err != nil {
		return Sent{}, err
	}

	envFrom := t.from
	if a, err := mail.ParseAddress(t.from); err == nil {
		envFrom = a.Address
	}
	toList, err := mail.ParseAddressList(m.To)
	if err != nil {
		return Sent{}, fmt.Errorf("smtp: invalid To %q: %w", m.To, err)
	}
	rcpts := make([]string, 0, len(toList))
	for _, a := range toList {
		rcpts = append(rcpts, a.Address)
	}
	if len(rcpts) == 0 {
		return Sent{}, errors.New("smtp: no recipients")
	}

	deadline := time.Now().Add(2 * time.Minute)
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	var dialer net.Dialer
	dialer.Timeout = 15 * time.Second
	conn, err := dialer.DialContext(ctx, "tcp", t.addr)
	if err != nil {
		return Sent{}, fmt.Errorf("smtp: dial %s: %w", t.addr, err)
	}
	_ = conn.SetDeadline(deadline)

	c, err := smtp.NewClient(conn, t.host)
	if err != nil {
		_ = conn.Close()
		return Sent{}, fmt.Errorf("smtp: handshake: %w", err)
	}
	defer c.Close()

	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: t.host, MinVersion: tls.VersionTLS12}); err != nil {
			return Sent{}, fmt.Errorf("smtp: starttls: %w", err)
		}
	}
	if t.username != "" {
		if err := c.Auth(smtp.PlainAuth("", t.username, t.password, t.host)); err != nil {
			return Sent{}, fmt.Errorf("smtp: auth: %w", err)
		}
	}
	if err := c.Mail(envFrom); err != nil {
		return Sent{}, fmt.Errorf("smtp: MAIL FROM: %w", err)
	}
	for _, rcpt := range rcpts {
		if err := c.Rcpt(rcpt); err != nil {
			return Sent{}, fmt.Errorf("smtp: RCPT TO <%s>: %w", rcpt, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return Sent{}, fmt.Errorf("smtp: DATA: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		_ = w.Close()
		return Sent{}, fmt.Errorf("smtp: write data: %w", err)
	}
	if err := w.Close(); err != nil {
		return Sent{}, fmt.Errorf("smtp: finish data: %w", err)
	}
	_ = c.Quit()
	return Sent{MessageID: messageID}, nil
}
