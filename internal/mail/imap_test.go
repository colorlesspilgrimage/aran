package mail

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeIMAP struct {
	ln       net.Listener
	username string
	password string
	msgs     map[int64][]byte
	order    []int64

	mu          sync.Mutex
	cmds        []string
	searchSince string
	logins      int
}

func startFakeIMAP(t *testing.T, username, password string, msgs map[int64][]byte) *fakeIMAP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	f := &fakeIMAP{ln: ln, username: username, password: password, msgs: msgs}
	for uid := range msgs {
		f.order = append(f.order, uid)
	}
	// deterministic ascending order
	for i := 0; i < len(f.order); i++ {
		for j := i + 1; j < len(f.order); j++ {
			if f.order[j] < f.order[i] {
				f.order[i], f.order[j] = f.order[j], f.order[i]
			}
		}
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.handle(conn)
		}
	}()
	return f
}

func (f *fakeIMAP) port() int {
	return f.ln.Addr().(*net.TCPAddr).Port
}

func (f *fakeIMAP) record(line string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, line)
}

func (f *fakeIMAP) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.cmds))
	copy(out, f.cmds)
	return out
}

func (f *fakeIMAP) setSince(v string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searchSince = v
}

func (f *fakeIMAP) getSince() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.searchSince
}

func (f *fakeIMAP) handle(conn net.Conn) {
	defer conn.Close()
	w := bufio.NewWriter(conn)
	write := func(s string) {
		_, _ = w.WriteString(s)
		_ = w.Flush()
	}
	write("* OK [CAPABILITY IMAP4rev1] fake ready\r\n")
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		f.record(line)
		toks := parseIMAPLine(line)
		if len(toks) < 2 {
			continue
		}
		tag := toks[0]
		switch strings.ToUpper(toks[1]) {
		case "LOGIN":
			f.mu.Lock()
			f.logins++
			f.mu.Unlock()
			if len(toks) < 4 || toks[2] != f.username || toks[3] != f.password {
				write(tag + " NO [AUTHENTICATIONFAILED] Invalid credentials\r\n")
				continue
			}
			write(tag + " OK [CAPABILITY IMAP4rev1] logged in\r\n")
		case "SELECT":
			write("* 0 EXISTS\r\n")
			write("* OK [UIDVALIDITY 1] UIDs valid\r\n")
			write(tag + " OK [READ-WRITE] SELECT completed\r\n")
		case "UID":
			if len(toks) < 3 {
				write(tag + " BAD missing UID subcommand\r\n")
				continue
			}
			switch strings.ToUpper(toks[2]) {
			case "SEARCH":
				if len(toks) >= 5 && strings.EqualFold(toks[3], "SINCE") {
					f.setSince(toks[4])
				}
				parts := []string{"* SEARCH"}
				for _, uid := range f.order {
					parts = append(parts, strconv.FormatInt(uid, 10))
				}
				write(strings.Join(parts, " ") + "\r\n")
				write(tag + " OK SEARCH completed\r\n")
			case "FETCH":
				if len(toks) < 4 {
					write(tag + " BAD missing UID\r\n")
					continue
				}
				uid, err := strconv.ParseInt(toks[3], 10, 64)
				raw, ok := f.msgs[uid]
				if err != nil || !ok {
					write(tag + " NO no such message\r\n")
					continue
				}
				write(fmt.Sprintf("* 1 FETCH (UID %d BODY[] {%d}\r\n", uid, len(raw)))
				_, _ = w.Write(raw)
				write(")\r\n")
				write(tag + " OK FETCH completed\r\n")
			default:
				write(tag + " BAD unknown UID subcommand\r\n")
			}
		case "LOGOUT":
			write("* BYE logging out\r\n")
			write(tag + " OK LOGOUT completed\r\n")
			return
		case "STARTTLS":
			write(tag + " BAD starttls not supported\r\n")
		default:
			write(tag + " BAD unknown command\r\n")
		}
	}
}

// parseIMAPLine splits a command line on spaces, unquoting quoted strings.
func parseIMAPLine(line string) []string {
	var out []string
	for i := 0; i < len(line); {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			break
		}
		if line[i] == '"' {
			i++
			var sb strings.Builder
			for i < len(line) {
				if line[i] == '\\' && i+1 < len(line) {
					sb.WriteByte(line[i+1])
					i += 2
					continue
				}
				if line[i] == '"' {
					i++
					break
				}
				sb.WriteByte(line[i])
				i++
			}
			out = append(out, sb.String())
			continue
		}
		start := i
		for i < len(line) && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		out = append(out, line[start:i])
	}
	return out
}

func imapTestSecret(t *testing.T, port int, user, pass string) json.RawMessage {
	t.Helper()
	sec := map[string]any{
		"username":  user,
		"password":  pass,
		"imap_host": "127.0.0.1",
		"imap_port": port,
		"imap_tls":  "none",
		"host":      "smtp.example.com",
		"port":      587,
		"from":      "billing@creditor.com",
	}
	b, err := json.Marshal(sec)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestIMAPSourceFetch(t *testing.T) {
	raw := "From: Dana <dana@example.com>\r\n" +
		"To: cases+tok@creditor.com\r\n" +
		"Subject: Re: Invoice 42\r\n" +
		"Message-ID: <reply-1@example.com>\r\n" +
		"In-Reply-To: <orig@creditor.com>\r\n" +
		"References: <orig@creditor.com> <prev@creditor.com>\r\n" +
		"Date: Fri, 02 Jan 2026 15:04:05 +0000\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"I paid invoice 42."
	server := startFakeIMAP(t, "user1", `p"a\ss`, map[int64][]byte{7: []byte(raw)})

	src, err := NewSource(Config{Kind: "smtp", Secret: imapTestSecret(t, server.port(), "user1", `p"a\ss`)})
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	if _, ok := src.(*IMAPSource); !ok {
		t.Fatalf("source = %T, want *IMAPSource", src)
	}
	since := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	got, err := src.Fetch(context.Background(), since)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d messages, want 1", len(got))
	}
	in := got[0]
	if in.From != "Dana <dana@example.com>" {
		t.Errorf("From = %q", in.From)
	}
	if in.To != "cases+tok@creditor.com" {
		t.Errorf("To = %q", in.To)
	}
	if in.Subject != "Re: Invoice 42" {
		t.Errorf("Subject = %q", in.Subject)
	}
	if in.MessageID != "<reply-1@example.com>" {
		t.Errorf("MessageID = %q", in.MessageID)
	}
	if in.InReplyTo != "<orig@creditor.com>" {
		t.Errorf("InReplyTo = %q", in.InReplyTo)
	}
	if len(in.References) != 2 || in.References[0] != "<orig@creditor.com>" || in.References[1] != "<prev@creditor.com>" {
		t.Errorf("References = %v", in.References)
	}
	if in.Body != "I paid invoice 42." {
		t.Errorf("Body = %q", in.Body)
	}
	wantDate := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	if !in.ReceivedAt.Equal(wantDate) {
		t.Errorf("ReceivedAt = %v, want %v", in.ReceivedAt, wantDate)
	}
	if gotSince := server.getSince(); gotSince != "01-Jan-2026" {
		t.Errorf("SEARCH SINCE = %q, want 01-Jan-2026", gotSince)
	}
	cmds := server.commands()
	joined := strings.Join(cmds, "\n")
	for _, want := range []string{"SELECT INBOX", "UID SEARCH SINCE 01-Jan-2026", "UID FETCH 7 (BODY.PEEK[])", "LOGOUT"} {
		if !strings.Contains(strings.ToUpper(joined), strings.ToUpper(want)) {
			t.Errorf("commands missing %q:\n%s", want, joined)
		}
	}
}

func TestIMAPSourceMultipartAlternative(t *testing.T) {
	plain := "Pay invoice #42 now.\r\nSecond line."
	b64 := base64.StdEncoding.EncodeToString([]byte(plain))
	raw := "From: dana@example.com\r\n" +
		"To: billing@creditor.com\r\n" +
		"Subject: =?UTF-8?Q?Invoice_=2342_reminder?=\r\n" +
		"Message-ID: <m-2@example.com>\r\n" +
		"Date: Sat, 03 Jan 2026 09:00:00 +0000\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=\"bnd\"\r\n" +
		"\r\n" +
		"--bnd\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		b64 + "\r\n" +
		"--bnd\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n" +
		"\r\n" +
		"<p>HTML =3D fallback &amp; more</p>\r\n" +
		"--bnd--\r\n"
	server := startFakeIMAP(t, "u", "p", map[int64][]byte{11: []byte(raw)})
	src, err := NewSource(Config{Kind: "smtp", Secret: imapTestSecret(t, server.port(), "u", "p")})
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	got, err := src.Fetch(context.Background(), time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d messages, want 1", len(got))
	}
	if got[0].Subject != "Invoice #42 reminder" {
		t.Errorf("Subject = %q, want decoded encoded-word", got[0].Subject)
	}
	if got[0].Body != plain {
		t.Errorf("Body = %q, want %q", got[0].Body, plain)
	}
	if got[0].MessageID != "<m-2@example.com>" {
		t.Errorf("MessageID = %q", got[0].MessageID)
	}
}

func TestParseInboundMessageHTMLFallback(t *testing.T) {
	raw := "From: a@example.com\r\n" +
		"Subject: html only\r\n" +
		"Content-Type: text/html; charset=iso-8859-1\r\n" +
		"\r\n" +
		"<html><body><style>p{color:red}</style><p>Hello &amp; caf\xe9 <b>there</b></p></body></html>"
	in, err := parseInboundMessage([]byte(raw))
	if err != nil {
		t.Fatalf("parseInboundMessage: %v", err)
	}
	if in.Body != "Hello & café there" {
		t.Errorf("Body = %q", in.Body)
	}
	if !in.ReceivedAt.IsZero() {
		t.Errorf("ReceivedAt = %v, want zero when Date missing", in.ReceivedAt)
	}
}

func TestIMAPSourceLoginFailure(t *testing.T) {
	server := startFakeIMAP(t, "u", "correct", nil)
	src, err := NewSource(Config{Kind: "smtp", Secret: imapTestSecret(t, server.port(), "u", "wrong")})
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	_, err = src.Fetch(context.Background(), time.Now())
	if err == nil {
		t.Fatal("Fetch succeeded with wrong password, want error")
	}
	if !strings.Contains(err.Error(), "LOGIN") {
		t.Errorf("error = %v, want mention of LOGIN", err)
	}
	if !strings.Contains(err.Error(), "Invalid credentials") && !strings.Contains(err.Error(), "AUTHENTICATIONFAILED") {
		t.Errorf("error = %v, want server text", err)
	}
}

func TestNewIMAPSourceConfig(t *testing.T) {
	if _, err := NewSource(Config{Kind: "smtp"}); err == nil {
		t.Error("expected error for empty secret")
	}
	if _, err := NewSource(Config{Kind: "smtp", Secret: secretJSON(`{bad`)}); err == nil {
		t.Error("expected error for bad JSON")
	}
	_, err := NewSource(Config{Kind: "smtp", Secret: secretJSON(`{"username":"u","password":"p"}`)})
	if err == nil {
		t.Error("expected error for missing imap_host")
	} else if !strings.Contains(err.Error(), "imap_host") {
		t.Errorf("err = %v, want mention of imap_host", err)
	}
	if _, err := NewSource(Config{Kind: "smtp", Secret: secretJSON(`{"imap_host":"imap.example.com","imap_tls":"weird"}`)}); err == nil {
		t.Error("expected error for invalid imap_tls")
	}
	if _, err := NewSource(Config{Kind: "smtp", Secret: secretJSON(`{"imap_host":"imap.example.com","imap_port":99999}`)}); err == nil {
		t.Error("expected error for invalid imap_port")
	}

	src, err := NewSource(Config{Kind: "smtp", Secret: secretJSON(`{"username":"u","password":"p","imap_host":"imap.example.com"}`)})
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	imapSrc, ok := src.(*IMAPSource)
	if !ok {
		t.Fatalf("source = %T", src)
	}
	if imapSrc.addr != "imap.example.com:993" {
		t.Errorf("addr = %q, want imap.example.com:993", imapSrc.addr)
	}
	if imapSrc.tlsMode != "tls" {
		t.Errorf("tlsMode = %q, want tls", imapSrc.tlsMode)
	}
	if imapSrc.username != "u" || imapSrc.password != "p" {
		t.Errorf("credentials = %q/%q, want defaults from username/password", imapSrc.username, imapSrc.password)
	}

	src2, err := NewSource(Config{Kind: "smtp", Secret: secretJSON(`{"username":"u","password":"p","imap_host":"imap.example.com","imap_username":"iu","imap_password":"ip","imap_tls":"STARTTLS"}`)})
	if err != nil {
		t.Fatalf("NewSource overrides: %v", err)
	}
	imapSrc2 := src2.(*IMAPSource)
	if imapSrc2.username != "iu" || imapSrc2.password != "ip" || imapSrc2.tlsMode != "starttls" {
		t.Errorf("overrides = %q/%q/%q", imapSrc2.username, imapSrc2.password, imapSrc2.tlsMode)
	}
}
