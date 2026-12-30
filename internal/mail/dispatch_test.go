package mail

import (
	"errors"
	"testing"
)

func TestNewTransportDispatch(t *testing.T) {
	tr, err := NewTransport(Config{Kind: "fake"})
	if err != nil {
		t.Fatalf("fake: %v", err)
	}
	if _, ok := tr.(*FakeMail); !ok || tr.Name() != "fake" {
		t.Fatalf("fake transport = %T (%s)", tr, tr.Name())
	}

	tr, err = NewTransport(Config{Kind: " SMTP ", Address: "billing@creditor.com", Secret: secretJSON(`{"host":"smtp.example.com","port":587,"username":"u","password":"p","from":"billing@creditor.com"}`)})
	if err != nil {
		t.Fatalf("smtp: %v", err)
	}
	if _, ok := tr.(*SMTPTransport); !ok || tr.Name() != "smtp" {
		t.Fatalf("smtp transport = %T (%s)", tr, tr.Name())
	}

	tr, err = NewTransport(Config{Kind: "GMAIL", Address: "billing@creditor.com", Secret: secretJSON(`{"access_token":"tok","expiry":"2099-01-01T00:00:00Z"}`)})
	if err != nil {
		t.Fatalf("gmail: %v", err)
	}
	if _, ok := tr.(*GmailTransport); !ok || tr.Name() != "gmail" {
		t.Fatalf("gmail transport = %T (%s)", tr, tr.Name())
	}

	for _, kind := range []string{"graph", "imap", "carrier-pigeon", ""} {
		if _, err := NewTransport(Config{Kind: kind}); !errors.Is(err, ErrNotSupported) {
			t.Errorf("NewTransport(%q) err = %v, want ErrNotSupported", kind, err)
		}
	}
}

func TestNewSourceDispatch(t *testing.T) {
	src, err := NewSource(Config{Kind: "fake"})
	if err != nil {
		t.Fatalf("fake: %v", err)
	}
	if _, ok := src.(*FakeMail); !ok || src.Name() != "fake" {
		t.Fatalf("fake source = %T (%s)", src, src.Name())
	}

	src, err = NewSource(Config{Kind: "gmail", Address: "billing@creditor.com", Secret: secretJSON(`{"access_token":"tok","expiry":"2099-01-01T00:00:00Z"}`)})
	if err != nil {
		t.Fatalf("gmail: %v", err)
	}
	if _, ok := src.(*GmailSource); !ok || src.Name() != "gmail" {
		t.Fatalf("gmail source = %T (%s)", src, src.Name())
	}

	src, err = NewSource(Config{Kind: "smtp", Address: "billing@creditor.com", Secret: secretJSON(`{"host":"smtp.example.com","username":"u","password":"p","imap_host":"imap.example.com"}`)})
	if err != nil {
		t.Fatalf("smtp source: %v", err)
	}
	if _, ok := src.(*IMAPSource); !ok || src.Name() != "smtp" {
		t.Fatalf("smtp source = %T (%s)", src, src.Name())
	}

	for _, kind := range []string{"graph", "unknown", ""} {
		if _, err := NewSource(Config{Kind: kind}); !errors.Is(err, ErrNotSupported) {
			t.Errorf("NewSource(%q) err = %v, want ErrNotSupported", kind, err)
		}
	}
}

func TestGraphErrorIsClear(t *testing.T) {
	_, err := NewTransport(Config{Kind: "graph"})
	if !errors.Is(err, ErrNotSupported) {
		t.Fatalf("err = %v, want ErrNotSupported", err)
	}
	if got := err.Error(); got == "" || !contains(got, "graph") {
		t.Errorf("err = %q, want mention of graph", got)
	}
	_, err = NewSource(Config{Kind: "graph"})
	if !errors.Is(err, ErrNotSupported) || !contains(err.Error(), "graph") {
		t.Errorf("source graph err = %v", err)
	}
}

func TestNewSMTPTransportConfig(t *testing.T) {
	if _, err := NewSMTPTransport(Config{Kind: "smtp"}); err == nil {
		t.Error("expected error for missing secret")
	}
	if _, err := NewSMTPTransport(Config{Kind: "smtp", Secret: secretJSON(`{bad`)}); err == nil {
		t.Error("expected error for bad JSON")
	}
	if _, err := NewSMTPTransport(Config{Kind: "smtp", Secret: secretJSON(`{"port":587}`)}); err == nil {
		t.Error("expected error for missing host")
	}
	if _, err := NewSMTPTransport(Config{Kind: "smtp", Secret: secretJSON(`{"host":"smtp.example.com"}`)}); err == nil {
		t.Error("expected error for missing from address")
	}
	if _, err := NewSMTPTransport(Config{Kind: "smtp", Secret: secretJSON(`{"host":"smtp.example.com","port":99999,"from":"a@b.com"}`)}); err == nil {
		t.Error("expected error for invalid port")
	}
	if _, err := NewSMTPTransport(Config{Kind: "smtp", Secret: secretJSON(`{"host":"smtp.example.com","from":"not an address"}`)}); err == nil {
		t.Error("expected error for invalid from")
	}

	tr, err := NewSMTPTransport(Config{Kind: "smtp", Address: "fallback@example.com", Secret: secretJSON(`{"host":"smtp.example.com","port":"2525","username":"u","password":"p"}`)})
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if tr.addr != "smtp.example.com:2525" {
		t.Errorf("addr = %q", tr.addr)
	}
	if tr.from != "fallback@example.com" {
		t.Errorf("from = %q, want config address fallback", tr.from)
	}
	if tr.username != "u" || tr.password != "p" {
		t.Errorf("credentials = %q/%q", tr.username, tr.password)
	}

	tr2, err := NewSMTPTransport(Config{Kind: "smtp", Secret: secretJSON(`{"host":"smtp.example.com","from":"billing@creditor.com"}`)})
	if err != nil {
		t.Fatalf("default port: %v", err)
	}
	if tr2.addr != "smtp.example.com:587" {
		t.Errorf("default addr = %q, want :587", tr2.addr)
	}
}

func TestNewSMTPTransportSendInvalidTo(t *testing.T) {
	tr, err := NewSMTPTransport(Config{Kind: "smtp", Secret: secretJSON(`{"host":"127.0.0.1","port":1,"from":"billing@creditor.com"}`)})
	if err != nil {
		t.Fatal(err)
	}
	// No network is touched: validation fails before dialing.
	if _, err := tr.Send(t.Context(), Outbound{To: "", Subject: "s", Body: "b"}); err == nil {
		t.Error("expected error for empty To")
	}
}
