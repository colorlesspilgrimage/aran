package mail

import (
	"bytes"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
)

func TestBuildMessageRoundTrip(t *testing.T) {
	body := "Hello Dana,\n\nInvoice 42 for $120.00 is due today.\n— Übersicht ✓\n"
	in := Outbound{
		To:      "Dana Debtor <dana@example.com>",
		Subject: "Zahlungserinnerung für Rechnung 42 — überfällig",
		Body:    body,
		ReplyTo: "cases+abc123@mail.creditor.com",
		Headers: map[string]string{
			"X-Aran-Case":  "case_01",
			"X-Custom-Var": "value",
		},
	}
	raw, err := BuildMessage(in, "Creditor Billing <billing@creditor.com>", "<msg-1@creditor.com>", "<orig@creditor.com>", []string{"orig@creditor.com", "<prev@creditor.com>"})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	if !bytes.Contains(raw, []byte("\r\n")) {
		t.Fatalf("message has no CRLF line endings: %q", raw)
	}

	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("net/mail ReadMessage: %v", err)
	}
	if got := msg.Header.Get("From"); got != "Creditor Billing <billing@creditor.com>" {
		t.Errorf("From = %q", got)
	}
	if got := msg.Header.Get("To"); got != "Dana Debtor <dana@example.com>" {
		t.Errorf("To = %q", got)
	}
	if got := msg.Header.Get("Message-ID"); got != "<msg-1@creditor.com>" {
		t.Errorf("Message-ID = %q", got)
	}
	if got := msg.Header.Get("Reply-To"); got != "cases+abc123@mail.creditor.com" {
		t.Errorf("Reply-To = %q", got)
	}
	if got := msg.Header.Get("In-Reply-To"); got != "<orig@creditor.com>" {
		t.Errorf("In-Reply-To = %q", got)
	}
	if got := msg.Header.Get("References"); got != "<orig@creditor.com> <prev@creditor.com>" {
		t.Errorf("References = %q", got)
	}
	if got := msg.Header.Get("MIME-Version"); got != "1.0" {
		t.Errorf("MIME-Version = %q", got)
	}
	if got := msg.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := msg.Header.Get("Content-Transfer-Encoding"); got != "quoted-printable" {
		t.Errorf("Content-Transfer-Encoding = %q", got)
	}
	if _, err := mail.ParseDate(msg.Header.Get("Date")); err != nil {
		t.Errorf("Date header %q: %v", msg.Header.Get("Date"), err)
	}
	if _, err := mail.ParseAddress(msg.Header.Get("From")); err != nil {
		t.Errorf("From not parseable: %v", err)
	}
	if _, err := mail.ParseAddress(msg.Header.Get("To")); err != nil {
		t.Errorf("To not parseable: %v", err)
	}

	dec := new(mime.WordDecoder)
	subj, err := dec.DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("decode subject: %v", err)
	}
	if subj != in.Subject {
		t.Errorf("Subject = %q, want %q", subj, in.Subject)
	}

	// Custom headers come through.
	if got := msg.Header.Get("X-Aran-Case"); got != "case_01" {
		t.Errorf("X-Aran-Case = %q", got)
	}
	if got := msg.Header.Get("X-Custom-Var"); got != "value" {
		t.Errorf("X-Custom-Var = %q", got)
	}

	qp, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatalf("read quoted-printable body: %v", err)
	}
	decoded := strings.ReplaceAll(string(qp), "\r\n", "\n")
	if decoded != body {
		t.Errorf("body = %q, want %q", decoded, body)
	}
}

func TestBuildMessageDefaults(t *testing.T) {
	raw, err := BuildMessage(Outbound{
		To:      "dana@example.com",
		Subject: "Plain subject",
		Body:    "Line one\nLine two",
	}, "billing@creditor.com", "", "", nil)
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if got := msg.Header.Get("Reply-To"); got != "billing@creditor.com" {
		t.Errorf("default Reply-To = %q, want from address", got)
	}
	id := msg.Header.Get("Message-ID")
	if !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, ">") || !strings.Contains(id, "@creditor.com>") {
		t.Errorf("generated Message-ID = %q", id)
	}
	if got := msg.Header.Get("In-Reply-To"); got != "" {
		t.Errorf("unexpected In-Reply-To %q", got)
	}
	if got := msg.Header.Get("References"); got != "" {
		t.Errorf("unexpected References %q", got)
	}
	// Plain text should survive; the short body must be readable without
	// decoding surprises.
	body, err := io.ReadAll(msg.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "=3D") {
		t.Errorf("unexpected encoding: %q", body)
	}
}

func TestBuildMessageReservedCustomHeaderIgnored(t *testing.T) {
	raw, err := BuildMessage(Outbound{
		To:      "dana@example.com",
		Subject: "Real",
		Body:    "hi",
		ReplyTo: "cases+tok@creditor.com",
		Headers: map[string]string{"Subject": "Forged", "To": "evil@example.com", "X-Ok": "1"},
	}, "billing@creditor.com", "<id@creditor.com>", "", nil)
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Header.Get("To"); got != "dana@example.com" {
		t.Errorf("To overridden: %q", got)
	}
	dec := new(mime.WordDecoder)
	subj, _ := dec.DecodeHeader(msg.Header.Get("Subject"))
	if subj != "Real" {
		t.Errorf("Subject overridden: %q", subj)
	}
	if got := msg.Header.Get("X-Ok"); got != "1" {
		t.Errorf("X-Ok = %q", got)
	}
}

func TestBuildMessageValidation(t *testing.T) {
	valid := Outbound{To: "dana@example.com", Subject: "s", Body: "b"}
	cases := []struct {
		name string
		m    Outbound
		from string
		subj string
		refs []string
	}{
		{name: "empty from", m: valid, from: ""},
		{name: "bad from", m: valid, from: "not an address"},
		{name: "empty to", m: Outbound{Subject: "s", Body: "b"}, from: "billing@creditor.com"},
		{name: "bad to", m: Outbound{To: "not an address", Subject: "s", Body: "b"}, from: "billing@creditor.com"},
		{name: "subject newline", m: Outbound{To: "dana@example.com", Subject: "s\r\nBcc: x@y.com", Body: "b"}, from: "billing@creditor.com"},
		{name: "custom header newline", m: Outbound{To: "dana@example.com", Subject: "s", Body: "b", Headers: map[string]string{"X-Test": "a\nb"}}, from: "billing@creditor.com"},
		{name: "custom header bad name", m: Outbound{To: "dana@example.com", Subject: "s", Body: "b", Headers: map[string]string{"Bad Name": "v"}}, from: "billing@creditor.com"},
		{name: "bad reply-to", m: Outbound{To: "dana@example.com", Subject: "s", Body: "b", ReplyTo: "bad"}, from: "billing@creditor.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildMessage(tc.m, tc.from, "", "", tc.refs); err == nil {
				t.Fatalf("expected error, got nil")
			}
		})
	}
}
