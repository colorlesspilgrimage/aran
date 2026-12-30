package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

const (
	// DefaultGmailBaseURL is the Gmail REST API root.
	DefaultGmailBaseURL  = "https://gmail.googleapis.com/gmail/v1"
	defaultGmailTokenURL = "https://oauth2.googleapis.com/token"
	gmailAuthURL         = "https://accounts.google.com/o/oauth2/auth"

	gmailSendScope     = "https://www.googleapis.com/auth/gmail.send"
	gmailReadonlyScope = "https://www.googleapis.com/auth/gmail.readonly"
)

// gmailSecret is the JSON stored in Config.Secret for kind "gmail".
type gmailSecret struct {
	AccessToken  string       `json:"access_token"`
	RefreshToken string       `json:"refresh_token"`
	ClientID     string       `json:"client_id"`
	ClientSecret string       `json:"client_secret"`
	Expiry       flexibleTime `json:"expiry"`
	TokenURL     string       `json:"token_url"`
}

// flexibleTime accepts an RFC3339 string, a Unix timestamp in seconds, or a
// null/empty value. It lets stored OAuth secrets round-trip from any encoder.
type flexibleTime struct {
	time.Time
}

func (t *flexibleTime) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == `""` {
		t.Time = time.Time{}
		return nil
	}
	if len(s) >= 2 && s[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		if strings.TrimSpace(str) == "" {
			t.Time = time.Time{}
			return nil
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
			if parsed, err := time.Parse(layout, str); err == nil {
				t.Time = parsed
				return nil
			}
		}
		return fmt.Errorf("mail: invalid time %q", str)
	}
	var secs float64
	if err := json.Unmarshal(b, &secs); err != nil {
		return fmt.Errorf("mail: invalid time %s", s)
	}
	if secs == 0 {
		t.Time = time.Time{}
		return nil
	}
	t.Time = time.Unix(int64(secs), 0).UTC()
	return nil
}

// gmailAuth owns the OAuth2 token and refreshes it through oauth2 when it
// expires.
type gmailAuth struct {
	mu   sync.Mutex
	conf *oauth2.Config
	tok  *oauth2.Token
}

func newGmailAuth(cfg Config) (*gmailAuth, error) {
	if len(cfg.Secret) == 0 || strings.TrimSpace(string(cfg.Secret)) == "null" {
		return nil, errors.New("gmail: config secret is empty")
	}
	var sec gmailSecret
	if err := json.Unmarshal(cfg.Secret, &sec); err != nil {
		return nil, fmt.Errorf("gmail: decode secret: %w", err)
	}
	if sec.AccessToken == "" && sec.RefreshToken == "" {
		return nil, errors.New("gmail: secret needs access_token or refresh_token")
	}
	clientID := sec.ClientID
	if clientID == "" {
		clientID = cfg.ClientID
	}
	tokenURL := sec.TokenURL
	if tokenURL == "" {
		tokenURL = defaultGmailTokenURL
	}
	conf := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: sec.ClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL:  gmailAuthURL,
			TokenURL: tokenURL,
		},
		Scopes: []string{gmailSendScope, gmailReadonlyScope},
	}
	tok := &oauth2.Token{
		AccessToken:  sec.AccessToken,
		RefreshToken: sec.RefreshToken,
		TokenType:    "Bearer",
		Expiry:       sec.Expiry.Time,
	}
	return &gmailAuth{conf: conf, tok: tok}, nil
}

func (a *gmailAuth) token(ctx context.Context) (*oauth2.Token, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tok.Valid() {
		return a.tok, nil
	}
	if a.tok.RefreshToken == "" {
		return nil, errors.New("gmail: access token expired and no refresh_token")
	}
	seed := &oauth2.Token{RefreshToken: a.tok.RefreshToken}
	ts := a.conf.TokenSource(ctx, seed)
	nt, err := ts.Token()
	if err != nil {
		return nil, fmt.Errorf("gmail: refresh token: %w", err)
	}
	if nt.RefreshToken == "" {
		nt.RefreshToken = a.tok.RefreshToken
	}
	if nt.TokenType == "" {
		nt.TokenType = "Bearer"
	}
	a.tok = nt
	return nt, nil
}

// gmailClient is the shared REST + OAuth2 client for Gmail transport/source.
type gmailClient struct {
	addr    string
	baseURL string
	http    *http.Client
	auth    *gmailAuth
}

func newGmailClient(cfg Config) (*gmailClient, error) {
	addr := strings.TrimSpace(cfg.Address)
	if addr == "" {
		return nil, errors.New("gmail: config address is required")
	}
	if _, err := mail.ParseAddress(addr); err != nil {
		return nil, fmt.Errorf("gmail: invalid address %q: %w", addr, err)
	}
	auth, err := newGmailAuth(cfg)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultGmailBaseURL
	}
	return &gmailClient{
		addr:    addr,
		baseURL: base,
		http:    &http.Client{Timeout: 30 * time.Second},
		auth:    auth,
	}, nil
}

// doJSON performs one authenticated JSON request against the Gmail REST API
// and returns the response body.
func (c *gmailClient) doJSON(ctx context.Context, method, path string, query url.Values, body any) ([]byte, error) {
	tok, err := c.auth.token(ctx)
	if err != nil {
		return nil, err
	}
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("gmail: encode request: %w", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return nil, fmt.Errorf("gmail: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gmail: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("gmail: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(data)
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return nil, fmt.Errorf("gmail: %s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(snippet))
	}
	return data, nil
}

// GmailTransport sends mail via the Gmail REST API using OAuth2.
type GmailTransport struct {
	c *gmailClient
}

var _ Transport = (*GmailTransport)(nil)

// NewGmailTransport builds a Gmail transport from Config.
func NewGmailTransport(cfg Config) (*GmailTransport, error) {
	c, err := newGmailClient(cfg)
	if err != nil {
		return nil, err
	}
	return &GmailTransport{c: c}, nil
}

func (t *GmailTransport) Name() string { return "gmail" }

// Send builds the RFC 5322 message and posts it as base64url raw to
// users/me/messages/send.
func (t *GmailTransport) Send(ctx context.Context, m Outbound) (Sent, error) {
	if strings.TrimSpace(m.To) == "" {
		return Sent{}, errors.New("gmail: empty To address")
	}
	messageID := generateMessageID(t.c.addr)
	raw, err := BuildMessage(m, t.c.addr, messageID, "", nil)
	if err != nil {
		return Sent{}, err
	}
	payload := struct {
		Raw string `json:"raw"`
	}{
		Raw: base64.RawURLEncoding.EncodeToString(raw),
	}
	if _, err := t.c.doJSON(ctx, http.MethodPost, "/users/me/messages/send", nil, payload); err != nil {
		return Sent{}, err
	}
	return Sent{MessageID: messageID}, nil
}

// GmailSource fetches inbound mail via the Gmail REST API using OAuth2.
type GmailSource struct {
	c *gmailClient
}

var _ Source = (*GmailSource)(nil)

// NewGmailSource builds a Gmail source from Config.
func NewGmailSource(cfg Config) (*GmailSource, error) {
	c, err := newGmailClient(cfg)
	if err != nil {
		return nil, err
	}
	return &GmailSource{c: c}, nil
}

func (s *GmailSource) Name() string { return "gmail" }

type gmailListResponse struct {
	Messages []struct {
		ID       string `json:"id"`
		ThreadID string `json:"threadId"`
	} `json:"messages"`
	NextPageToken string `json:"nextPageToken"`
}

type gmailHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type gmailBody struct {
	Size int    `json:"size"`
	Data string `json:"data"`
}

type gmailPart struct {
	PartID   string        `json:"partId"`
	MimeType string        `json:"mimeType"`
	Filename string        `json:"filename"`
	Headers  []gmailHeader `json:"headers"`
	Body     gmailBody     `json:"body"`
	Parts    []gmailPart   `json:"parts"`
}

type gmailMessage struct {
	ID           string    `json:"id"`
	ThreadID     string    `json:"threadId"`
	LabelIDs     []string  `json:"labelIds"`
	Snippet      string    `json:"snippet"`
	InternalDate string    `json:"internalDate"`
	Payload      gmailPart `json:"payload"`
	SizeEstimate int       `json:"sizeEstimate"`
	HistoryID    string    `json:"historyId"`
	Raw          string    `json:"raw"`
}

// Fetch lists messages newer than since (newer_than:<days>d, maxResults=50)
// and parses each full message into an Inbound.
func (s *GmailSource) Fetch(ctx context.Context, since time.Time) ([]Inbound, error) {
	days := 1
	if !since.IsZero() {
		d := int(math.Ceil(time.Since(since).Hours() / 24))
		if d < 1 {
			d = 1
		}
		days = d
	}
	query := fmt.Sprintf("newer_than:%dd", days)

	var out []Inbound
	pageToken := ""
	for page := 0; page < 50; page++ {
		params := url.Values{}
		params.Set("q", query)
		params.Set("maxResults", "50")
		if pageToken != "" {
			params.Set("pageToken", pageToken)
		}
		data, err := s.c.doJSON(ctx, http.MethodGet, "/users/me/messages", params, nil)
		if err != nil {
			return nil, err
		}
		var list gmailListResponse
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, fmt.Errorf("gmail: decode message list: %w", err)
		}
		for _, ref := range list.Messages {
			msgData, err := s.c.doJSON(ctx, http.MethodGet, "/users/me/messages/"+url.PathEscape(ref.ID), url.Values{"format": {"full"}}, nil)
			if err != nil {
				return nil, err
			}
			var gm gmailMessage
			if err := json.Unmarshal(msgData, &gm); err != nil {
				return nil, fmt.Errorf("gmail: decode message %s: %w", ref.ID, err)
			}
			in, err := parseGmailMessage(gm)
			if err != nil {
				return nil, fmt.Errorf("gmail: parse message %s: %w", ref.ID, err)
			}
			out = append(out, in)
		}
		if list.NextPageToken == "" {
			break
		}
		pageToken = list.NextPageToken
	}
	return out, nil
}

func parseGmailMessage(gm gmailMessage) (Inbound, error) {
	headers := make(map[string]string, len(gm.Payload.Headers))
	for _, h := range gm.Payload.Headers {
		headers[strings.ToLower(strings.TrimSpace(h.Name))] = strings.TrimSpace(h.Value)
	}
	body, found, err := findTextPlain(gm.Payload)
	if err != nil {
		return Inbound{}, err
	}
	if !found {
		body = ""
	}
	in := Inbound{
		From:       headers["from"],
		To:         headers["to"],
		Subject:    headers["subject"],
		Body:       body,
		MessageID:  headers["message-id"],
		InReplyTo:  headers["in-reply-to"],
		References: splitReferences(headers["references"]),
		ReceivedAt: parseReceivedAt(gm, headers["date"]),
	}
	return in, nil
}

func splitReferences(value string) []string {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) == 0 {
		return nil
	}
	return fields
}

func parseReceivedAt(gm gmailMessage, dateHeader string) time.Time {
	if gm.InternalDate != "" {
		if ms, err := strconv.ParseInt(strings.TrimSpace(gm.InternalDate), 10, 64); err == nil && ms > 0 {
			return time.UnixMilli(ms).UTC()
		}
	}
	if dateHeader != "" {
		if t, err := mail.ParseDate(dateHeader); err == nil {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}

// findTextPlain walks a Gmail MIME payload tree and returns the first
// text/plain part's decoded body.
func findTextPlain(p gmailPart) (string, bool, error) {
	if strings.EqualFold(p.MimeType, "text/plain") && p.Filename == "" {
		if strings.TrimSpace(p.Body.Data) == "" {
			return "", true, nil
		}
		b, err := decodeBase64URL(p.Body.Data)
		if err != nil {
			return "", true, fmt.Errorf("decode text/plain: %w", err)
		}
		return string(b), true, nil
	}
	for _, child := range p.Parts {
		data, found, err := findTextPlain(child)
		if err != nil || found {
			return data, found, err
		}
	}
	return "", false, nil
}

// decodeBase64URL decodes Gmail's URL-safe base64 with or without padding.
func decodeBase64URL(s string) ([]byte, error) {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.StdEncoding,
	} {
		if b, err := enc.DecodeString(cleaned); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64url data")
}
