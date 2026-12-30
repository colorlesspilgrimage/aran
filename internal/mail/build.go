package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"sort"
	"strings"
	"time"
)

var reservedHeaders = map[string]bool{
	"from":                      true,
	"to":                        true,
	"subject":                   true,
	"date":                      true,
	"message-id":                true,
	"reply-to":                  true,
	"in-reply-to":               true,
	"references":                true,
	"mime-version":              true,
	"content-type":              true,
	"content-transfer-encoding": true,
}

// BuildMessage renders an Outbound into an RFC 5322 plain-text message.
// The result is parseable by net/mail and carries From, To, Subject, Date,
// Message-ID, Reply-To, optional In-Reply-To/References, MIME-Version and a
// UTF-8 text/plain body encoded with quoted-printable.
func BuildMessage(m Outbound, fromAddress, messageID, inReplyTo string, references []string) ([]byte, error) {
	from := strings.TrimSpace(fromAddress)
	if from == "" {
		return nil, errors.New("mail: build message: empty From address")
	}
	if err := checkHeaderValue("From", from); err != nil {
		return nil, err
	}
	if _, err := mail.ParseAddress(from); err != nil {
		return nil, fmt.Errorf("mail: build message: invalid From %q: %w", from, err)
	}

	to := strings.TrimSpace(m.To)
	if to == "" {
		return nil, errors.New("mail: build message: empty To address")
	}
	if err := checkHeaderValue("To", to); err != nil {
		return nil, err
	}
	if _, err := mail.ParseAddressList(to); err != nil {
		return nil, fmt.Errorf("mail: build message: invalid To %q: %w", to, err)
	}

	if err := checkHeaderValue("Subject", m.Subject); err != nil {
		return nil, err
	}

	replyTo := strings.TrimSpace(m.ReplyTo)
	if replyTo == "" {
		replyTo = from
	}
	if err := checkHeaderValue("Reply-To", replyTo); err != nil {
		return nil, err
	}
	if _, err := mail.ParseAddressList(replyTo); err != nil {
		return nil, fmt.Errorf("mail: build message: invalid Reply-To %q: %w", replyTo, err)
	}

	if strings.TrimSpace(messageID) == "" {
		messageID = generateMessageID(from)
	}
	messageID = normalizeMessageID(messageID)
	if err := checkHeaderValue("Message-ID", messageID); err != nil {
		return nil, err
	}

	inReplyTo = strings.TrimSpace(inReplyTo)
	if inReplyTo != "" {
		inReplyTo = normalizeMessageID(inReplyTo)
		if err := checkHeaderValue("In-Reply-To", inReplyTo); err != nil {
			return nil, err
		}
	}

	var refs []string
	for _, r := range references {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		r = normalizeMessageID(r)
		if err := checkHeaderValue("References", r); err != nil {
			return nil, err
		}
		refs = append(refs, r)
	}

	var buf bytes.Buffer
	writeHeader := func(name, value string) {
		fmt.Fprintf(&buf, "%s: %s\r\n", name, value)
	}
	writeHeader("From", from)
	writeHeader("To", to)
	writeHeader("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	writeHeader("Date", time.Now().UTC().Format(time.RFC1123Z))
	writeHeader("Message-ID", messageID)
	writeHeader("Reply-To", replyTo)
	if inReplyTo != "" {
		writeHeader("In-Reply-To", inReplyTo)
	}
	if len(refs) > 0 {
		writeHeader("References", strings.Join(refs, " "))
	}

	// Extra headers, deterministic order, never overriding the core set.
	if len(m.Headers) > 0 {
		keys := make([]string, 0, len(m.Headers))
		for k := range m.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			key := strings.TrimSpace(k)
			if key == "" || reservedHeaders[strings.ToLower(key)] {
				continue
			}
			if err := checkHeaderName(key); err != nil {
				return nil, err
			}
			val := m.Headers[k]
			if err := checkHeaderValue(key, val); err != nil {
				return nil, err
			}
			writeHeader(key, val)
		}
	}

	writeHeader("MIME-Version", "1.0")
	writeHeader("Content-Type", "text/plain; charset=utf-8")
	writeHeader("Content-Transfer-Encoding", "quoted-printable")
	buf.WriteString("\r\n")

	body := strings.ReplaceAll(m.Body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	body = strings.ReplaceAll(body, "\n", "\r\n")

	qw := quotedprintable.NewWriter(&buf)
	if _, err := qw.Write([]byte(body)); err != nil {
		return nil, fmt.Errorf("mail: build message: encode body: %w", err)
	}
	if err := qw.Close(); err != nil {
		return nil, fmt.Errorf("mail: build message: encode body: %w", err)
	}
	return buf.Bytes(), nil
}

func checkHeaderName(name string) error {
	for _, r := range name {
		if r <= ' ' || r >= 127 || r == ':' {
			return fmt.Errorf("mail: build message: invalid header name %q", name)
		}
	}
	return nil
}

func checkHeaderValue(name, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("mail: build message: header %s contains newline", name)
	}
	return nil
}

func normalizeMessageID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "<")
	id = strings.TrimSuffix(id, ">")
	id = strings.TrimSpace(id)
	return "<" + id + ">"
}

// generateMessageID creates a unique Message-ID in the sender's domain.
func generateMessageID(fromAddress string) string {
	domain := "aran.local"
	if a, err := mail.ParseAddress(fromAddress); err == nil {
		if at := strings.LastIndex(a.Address, "@"); at >= 0 && at < len(a.Address)-1 {
			domain = a.Address[at+1:]
		}
	}
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("<%d.aran@%s>", time.Now().UnixNano(), domain)
	}
	return fmt.Sprintf("<%s@%s>", hex.EncodeToString(b[:]), domain)
}
