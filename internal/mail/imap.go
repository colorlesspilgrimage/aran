package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"time"
)

// imapSecret is the JSON stored in Config.Secret for kind "smtp". It is a
// superset of smtpSecret: the outbound fields are reused as defaults for the
// IMAP connection when the imap_* fields are omitted.
type imapSecret struct {
	Host     string  `json:"host"`
	Port     flexInt `json:"port"`
	Username string  `json:"username"`
	Password string  `json:"password"`
	From     string  `json:"from"`

	IMAPHost     string  `json:"imap_host"`
	IMAPPort     flexInt `json:"imap_port"`
	IMAPUsername string  `json:"imap_username"`
	IMAPPassword string  `json:"imap_password"`
	IMAPTLS      string  `json:"imap_tls"`
}

// IMAPSource fetches inbound mail from an IMAP4rev1 mailbox. It is the Source
// for mailbox kind "smtp".
type IMAPSource struct {
	host     string
	addr     string
	username string
	password string
	tlsMode  string // "tls", "starttls" or "none"
}

var _ Source = (*IMAPSource)(nil)

// NewIMAPSource builds an IMAP source from Config. Config.Secret is JSON
// extending the smtp secret with imap_host (required), imap_port (default
// 993), imap_username/imap_password (default username/password) and imap_tls
// ("tls" default implicit TLS, "starttls", or "none" for tests).
func NewIMAPSource(cfg Config) (*IMAPSource, error) {
	if len(cfg.Secret) == 0 || strings.TrimSpace(string(cfg.Secret)) == "null" {
		return nil, errors.New("imap: config secret is empty")
	}
	var sec imapSecret
	if err := json.Unmarshal(cfg.Secret, &sec); err != nil {
		return nil, fmt.Errorf("imap: decode secret: %w", err)
	}
	host := strings.TrimSpace(sec.IMAPHost)
	if host == "" {
		return nil, errors.New("imap: secret.imap_host is required")
	}
	port := int(sec.IMAPPort)
	if port == 0 {
		port = 993
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("imap: invalid port %d", port)
	}
	username := sec.IMAPUsername
	if username == "" {
		username = sec.Username
	}
	password := sec.IMAPPassword
	if password == "" {
		password = sec.Password
	}
	tlsMode := strings.ToLower(strings.TrimSpace(sec.IMAPTLS))
	if tlsMode == "" {
		tlsMode = "tls"
	}
	switch tlsMode {
	case "tls", "starttls", "none":
	default:
		return nil, fmt.Errorf("imap: invalid imap_tls %q (want tls, starttls or none)", sec.IMAPTLS)
	}
	return &IMAPSource{
		host:     host,
		addr:     net.JoinHostPort(host, strconv.Itoa(port)),
		username: username,
		password: password,
		tlsMode:  tlsMode,
	}, nil
}

func (s *IMAPSource) Name() string { return "smtp" }

// Fetch connects to the IMAP server, searches for messages received since
// the given time (minus a day of slack), fetches up to the 100 most recent
// and parses each RFC 5322 message into an Inbound.
func (s *IMAPSource) Fetch(ctx context.Context, since time.Time) ([]Inbound, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(2 * time.Minute)
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	dialer := net.Dialer{Timeout: 15 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return nil, fmt.Errorf("imap: dial %s: %w", s.addr, err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(deadline)

	tlsCfg := &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
	if s.tlsMode == "tls" {
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return nil, fmt.Errorf("imap: handshake: %w", err)
		}
		conn = tc
	}

	c := &imapClient{conn: conn, r: bufio.NewReader(conn), w: bufio.NewWriter(conn)}
	if err := c.readGreeting(); err != nil {
		return nil, err
	}

	if s.tlsMode == "starttls" {
		if _, err := c.do(ctx, "STARTTLS"); err != nil {
			return nil, fmt.Errorf("imap: STARTTLS failed: %w", err)
		}
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return nil, fmt.Errorf("imap: starttls handshake: %w", err)
		}
		conn = tc
		c.conn = conn
		c.r = bufio.NewReader(conn)
		c.w = bufio.NewWriter(conn)
	}

	if _, err := c.do(ctx, "LOGIN %s %s", imapQuote(s.username), imapQuote(s.password)); err != nil {
		return nil, fmt.Errorf("imap: LOGIN failed: %w", err)
	}
	defer func() { _, _ = c.do(ctx, "LOGOUT") }()

	if _, err := c.do(ctx, "SELECT INBOX"); err != nil {
		return nil, fmt.Errorf("imap: SELECT INBOX failed: %w", err)
	}

	searchCmd := "UID SEARCH ALL"
	if !since.IsZero() {
		date := since.Add(-24 * time.Hour).UTC().Format("02-Jan-2006")
		searchCmd = "UID SEARCH SINCE " + date
	}
	lines, err := c.do(ctx, "%s", searchCmd)
	if err != nil {
		return nil, fmt.Errorf("imap: UID SEARCH failed: %w", err)
	}
	uids := parseSearchUIDs(lines)
	if len(uids) > 100 {
		uids = uids[len(uids)-100:]
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })

	var out []Inbound
	for _, uid := range uids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lines, err := c.do(ctx, "UID FETCH %d (BODY.PEEK[])", uid)
		if err != nil {
			return nil, fmt.Errorf("imap: UID FETCH %d failed: %w", uid, err)
		}
		raw, ok := findFetchedBody(lines, uid)
		if !ok {
			continue
		}
		in, err := parseInboundMessage(raw)
		if err != nil {
			return nil, fmt.Errorf("imap: parse message %d: %w", uid, err)
		}
		out = append(out, in)
	}
	return out, nil
}

type imapClient struct {
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
	tag  int
}

type imapLine struct {
	segments []string
	literals [][]byte
}

func (l imapLine) text() string {
	return strings.Join(l.segments, " ")
}

func (c *imapClient) readLine() (imapLine, error) {
	var segs []string
	var lits [][]byte
	for {
		raw, err := c.r.ReadString('\n')
		if err != nil {
			if err == io.EOF && len(raw) == 0 {
				return imapLine{}, errors.New("imap: connection closed by server")
			}
			if err == io.EOF {
				// Treat a final unterminated line as a line.
				line := strings.TrimRight(raw, "\r\n")
				return imapLine{segments: append(segs, line), literals: lits}, nil
			}
			return imapLine{}, fmt.Errorf("imap: read: %w", err)
		}
		line := strings.TrimRight(raw, "\r\n")
		segs = append(segs, line)
		n, ok := imapLiteralMarker(line)
		if !ok {
			break
		}
		lit := make([]byte, n)
		if _, err := io.ReadFull(c.r, lit); err != nil {
			return imapLine{}, fmt.Errorf("imap: read literal: %w", err)
		}
		lits = append(lits, lit)
	}
	return imapLine{segments: segs, literals: lits}, nil
}

// imapLiteralMarker reports whether a response line ends with an IMAP literal
// marker such as "{123}" and returns its byte count.
func imapLiteralMarker(line string) (int, bool) {
	if !strings.HasSuffix(line, "}") {
		return 0, false
	}
	i := strings.LastIndexByte(line, '{')
	if i < 0 {
		return 0, false
	}
	inner := strings.TrimSuffix(line[i+1:len(line)-1], "+")
	if inner == "" {
		return 0, false
	}
	for _, r := range inner {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(inner)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func (c *imapClient) readGreeting() error {
	line, err := c.readLine()
	if err != nil {
		return err
	}
	fields := strings.Fields(line.text())
	if len(fields) < 2 || fields[0] != "*" {
		return fmt.Errorf("imap: unexpected greeting %q", line.text())
	}
	switch strings.ToUpper(fields[1]) {
	case "OK", "PREAUTH":
		return nil
	case "BYE":
		return fmt.Errorf("imap: server rejected connection: %s", strings.Join(fields[2:], " "))
	default:
		return fmt.Errorf("imap: unexpected greeting %q", line.text())
	}
}

func (c *imapClient) do(ctx context.Context, format string, args ...any) ([]imapLine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(2 * time.Minute)
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	_ = c.conn.SetDeadline(deadline)

	c.tag++
	tag := fmt.Sprintf("A%d", c.tag)
	cmd := fmt.Sprintf(format, args...)
	if _, err := c.w.WriteString(tag + " " + cmd + "\r\n"); err != nil {
		return nil, fmt.Errorf("imap: write %s: %w", tag, err)
	}
	if err := c.w.Flush(); err != nil {
		return nil, fmt.Errorf("imap: flush %s: %w", tag, err)
	}
	return c.readResponse(tag)
}

func (c *imapClient) readResponse(tag string) ([]imapLine, error) {
	var lines []imapLine
	for {
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		fields := strings.Fields(line.text())
		if len(fields) == 0 {
			continue
		}
		if fields[0] == tag {
			if len(fields) < 2 {
				return nil, fmt.Errorf("imap: malformed tagged response %q", line.text())
			}
			status := strings.ToUpper(fields[1])
			text := strings.Join(fields[2:], " ")
			switch status {
			case "OK":
				return lines, nil
			case "NO", "BAD":
				return nil, fmt.Errorf("imap: server returned %s %s", status, text)
			default:
				return nil, fmt.Errorf("imap: unexpected tagged response %q", line.text())
			}
		}
		lines = append(lines, line)
	}
}

func imapQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '"' || ch == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(ch)
	}
	b.WriteByte('"')
	return b.String()
}

func parseSearchUIDs(lines []imapLine) []int64 {
	var uids []int64
	for _, ln := range lines {
		fields := strings.Fields(ln.text())
		if len(fields) < 2 || fields[0] != "*" || !strings.EqualFold(fields[1], "SEARCH") {
			continue
		}
		for _, f := range fields[2:] {
			if n, err := strconv.ParseInt(f, 10, 64); err == nil && n > 0 {
				uids = append(uids, n)
			}
		}
	}
	return uids
}

func findFetchedBody(lines []imapLine, uid int64) ([]byte, bool) {
	want := strconv.FormatInt(uid, 10)
	for _, ln := range lines {
		fields := strings.Fields(ln.text())
		if len(fields) < 3 {
			continue
		}
		isFetch := false
		for _, f := range fields {
			if strings.EqualFold(f, "FETCH") {
				isFetch = true
				break
			}
		}
		if !isFetch || len(ln.literals) == 0 {
			continue
		}
		foundUID := ""
		for i := 0; i+1 < len(fields); i++ {
			if strings.EqualFold(fields[i], "UID") {
				foundUID = fields[i+1]
				break
			}
		}
		if foundUID != "" && foundUID != want {
			continue
		}
		return ln.literals[0], true
	}
	return nil, false
}

// parseInboundMessage parses a raw RFC 5322 message into an Inbound.
func parseInboundMessage(raw []byte) (Inbound, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Inbound{}, err
	}
	hdr := msg.Header
	bodyBytes, err := io.ReadAll(msg.Body)
	if err != nil {
		return Inbound{}, err
	}
	ct := hdr.Get("Content-Type")
	mt, params := parseContentType(ct)
	text, err := extractTextContent(mt, params, hdr.Get("Content-Transfer-Encoding"), bodyBytes, false)
	if err != nil {
		return Inbound{}, err
	}
	body := text.plain
	if !text.hasPlain {
		body = text.html
	}
	receivedAt := time.Time{}
	if date := strings.TrimSpace(hdr.Get("Date")); date != "" {
		if t, err := mail.ParseDate(date); err == nil {
			receivedAt = t.UTC()
		}
	}
	return Inbound{
		From:       strings.TrimSpace(hdr.Get("From")),
		To:         strings.TrimSpace(hdr.Get("To")),
		Subject:    decodeHeaderWords(hdr.Get("Subject")),
		Body:       body,
		MessageID:  strings.TrimSpace(hdr.Get("Message-ID")),
		InReplyTo:  strings.TrimSpace(hdr.Get("In-Reply-To")),
		References: splitReferences(hdr.Get("References")),
		ReceivedAt: receivedAt,
	}, nil
}

func decodeHeaderWords(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	dec := &mime.WordDecoder{}
	out, err := dec.DecodeHeader(s)
	if err != nil {
		return s
	}
	return out
}

type textExtract struct {
	plain    string
	hasPlain bool
	html     string
	hasHTML  bool
}

func parseContentType(ct string) (string, map[string]string) {
	ct = strings.TrimSpace(ct)
	if ct == "" {
		return "text/plain", nil
	}
	if mt, params, err := mime.ParseMediaType(ct); err == nil {
		return strings.ToLower(mt), params
	}
	base := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	if base == "" {
		base = "text/plain"
	}
	return base, nil
}

func extractTextContent(mediaType string, params map[string]string, cte string, body []byte, cteDecoded bool) (textExtract, error) {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	if mt == "" {
		mt = "text/plain"
	}
	if strings.HasPrefix(mt, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return textExtract{}, nil
		}
		mr := multipart.NewReader(bytes.NewReader(body), boundary)
		var res textExtract
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return textExtract{}, fmt.Errorf("multipart: %w", err)
			}
			pmt := part.Header.Get("Content-Type")
			media, pparams := parseContentType(pmt)
			data, readErr := io.ReadAll(part)
			_ = part.Close()
			if readErr != nil {
				return textExtract{}, readErr
			}
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(part.Header.Get("Content-Disposition"))), "attachment") {
				continue
			}
			pcte := part.Header.Get("Content-Transfer-Encoding")
			// mime/multipart transparently decodes quoted-printable parts.
			already := strings.EqualFold(strings.TrimSpace(pcte), "quoted-printable")
			sub, err := extractTextContent(media, pparams, pcte, data, already)
			if err != nil {
				return textExtract{}, err
			}
			if !res.hasPlain && sub.hasPlain {
				res.plain, res.hasPlain = sub.plain, true
			}
			if !res.hasHTML && sub.hasHTML {
				res.html, res.hasHTML = sub.html, true
			}
		}
		return res, nil
	}
	if mt != "text/plain" && mt != "text/html" {
		return textExtract{}, nil
	}
	decoded, err := decodeTransferEncoding(cte, body, cteDecoded)
	if err != nil {
		return textExtract{}, err
	}
	text := convertCharset(params["charset"], decoded)
	if mt == "text/plain" {
		return textExtract{plain: text, hasPlain: true}, nil
	}
	return textExtract{html: stripHTML(text), hasHTML: true}, nil
}

func decodeTransferEncoding(cte string, body []byte, alreadyDecoded bool) ([]byte, error) {
	if alreadyDecoded {
		return body, nil
	}
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		cleaned := strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\r', '\n':
				return -1
			}
			return r
		}, string(body))
		if b, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
			return b, nil
		}
		unpadded := strings.TrimRight(cleaned, "=")
		if b, err := base64.RawStdEncoding.DecodeString(unpadded); err == nil {
			return b, nil
		}
		return nil, errors.New("imap: invalid base64 body")
	case "quoted-printable":
		b, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		if err != nil {
			return nil, fmt.Errorf("imap: decode quoted-printable: %w", err)
		}
		return b, nil
	default:
		return body, nil
	}
}

func convertCharset(charset string, b []byte) string {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "", "utf-8", "utf8", "us-ascii", "ascii":
		return string(b)
	case "iso-8859-1", "iso8859-1", "latin1", "latin-1":
		var sb strings.Builder
		sb.Grow(len(b))
		for _, c := range b {
			sb.WriteRune(rune(c))
		}
		return sb.String()
	default:
		return string(b)
	}
}

// stripHTML removes HTML tags (including script/style contents) and unescapes
// basic entities.
func stripHTML(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != '<' {
			b.WriteByte(s[i])
			i++
			continue
		}
		rel := strings.IndexByte(s[i:], '>')
		if rel < 0 {
			break
		}
		tag := s[i+1 : i+rel]
		trimmed := strings.TrimSpace(tag)
		closing := strings.HasPrefix(trimmed, "/")
		name := strings.TrimPrefix(trimmed, "/")
		if idx := strings.IndexAny(name, " \t\r\n/"); idx >= 0 {
			name = name[:idx]
		}
		lowName := strings.ToLower(name)
		i += rel + 1
		if !closing && (lowName == "script" || lowName == "style") {
			closeTag := "</" + lowName
			if ci := strings.Index(strings.ToLower(s[i:]), closeTag); ci >= 0 {
				rest := s[i+ci:]
				if gt := strings.IndexByte(rest, '>'); gt >= 0 {
					i += ci + gt + 1
				} else {
					i = len(s)
				}
			} else {
				i = len(s)
			}
		}
	}
	return html.UnescapeString(b.String())
}
