package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultGraphBaseURL is the Microsoft Graph v1.0 root.
const DefaultGraphBaseURL = "https://graph.microsoft.com/v1.0"

const defaultGraphTokenURL = "https://login.microsoftonline.com/common/oauth2/v2.0/token"

// graphSecret is the JSON stored in Config.Secret for kind "graph".
//
// Two auth shapes are supported:
//   - delegated (default): refresh_token + client_id (+ optional client_secret)
//     acts as the signed-in user, using /me/...
//   - application: client_id + client_secret + tenant_id (no refresh_token)
//     uses client_credentials and acts on /users/{address}/...
type graphSecret struct {
	TenantID     string       `json:"tenant_id"`
	ClientID     string       `json:"client_id"`
	ClientSecret string       `json:"client_secret"`
	RefreshToken string       `json:"refresh_token"`
	AccessToken  string       `json:"access_token"`
	Expiry       flexibleTime `json:"expiry"`
	TokenURL     string       `json:"token_url"`
	BaseURL      string       `json:"base_url"`
	Scope        string       `json:"scope"`
}

// graphClient is a tiny Microsoft Graph client with token refresh.
type graphClient struct {
	base       string
	address    string
	sec        graphSecret
	tokenURL   string
	scope      string
	delegated  bool
	httpClient *http.Client

	mu     sync.Mutex
	access string
	expiry time.Time
}

func newGraphClient(cfg Config) (*graphClient, error) {
	if len(cfg.Secret) == 0 || strings.TrimSpace(string(cfg.Secret)) == "null" {
		return nil, errors.New("graph: config secret is empty")
	}
	var sec graphSecret
	if err := json.Unmarshal(cfg.Secret, &sec); err != nil {
		return nil, fmt.Errorf("graph: decode secret: %w", err)
	}
	if sec.ClientID == "" {
		sec.ClientID = cfg.ClientID
	}
	if sec.ClientID == "" {
		return nil, errors.New("graph: secret needs client_id")
	}
	delegated := sec.RefreshToken != ""
	if !delegated && sec.ClientSecret == "" {
		return nil, errors.New("graph: secret needs refresh_token (delegated) or client_secret (application)")
	}
	base := strings.TrimRight(firstNonEmpty(sec.BaseURL, cfg.BaseURL, DefaultGraphBaseURL), "/")
	tokenURL := firstNonEmpty(sec.TokenURL, defaultGraphTokenURL)
	if strings.Contains(tokenURL, "/common/") && sec.TenantID != "" {
		tokenURL = strings.Replace(tokenURL, "/common/", "/"+url.PathEscape(sec.TenantID)+"/", 1)
	}
	scope := strings.TrimSpace(sec.Scope)
	if scope == "" {
		if delegated {
			scope = "https://graph.microsoft.com/.default offline_access"
		} else {
			scope = "https://graph.microsoft.com/.default"
		}
	}
	gc := &graphClient{
		base:       base,
		address:    strings.TrimSpace(cfg.Address),
		sec:        sec,
		tokenURL:   tokenURL,
		scope:      scope,
		delegated:  delegated,
		httpClient: &http.Client{Timeout: 30 * time.Second},
		access:     sec.AccessToken,
		expiry:     sec.Expiry.Time,
	}
	return gc, nil
}

// pathRoot returns the Graph path prefix: /me for delegated auth, otherwise
// /users/{address} for application auth.
func (g *graphClient) pathRoot() string {
	if g.delegated {
		return g.base + "/me"
	}
	return g.base + "/users/" + url.PathEscape(g.address)
}

// token returns a valid bearer token, refreshing it when it is missing or
// within a minute of expiry.
func (g *graphClient) token(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.access != "" && (g.expiry.IsZero() || time.Until(g.expiry) > time.Minute) {
		return g.access, nil
	}
	form := url.Values{}
	if g.delegated {
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", g.sec.RefreshToken)
		form.Set("scope", g.scope)
	} else {
		form.Set("grant_type", "client_credentials")
		form.Set("scope", "https://graph.microsoft.com/.default")
	}
	form.Set("client_id", g.sec.ClientID)
	if g.sec.ClientSecret != "" {
		form.Set("client_secret", g.sec.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("graph: token request: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("graph: token endpoint %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", fmt.Errorf("graph: decode token: %w", err)
	}
	if tok.AccessToken == "" {
		return "", errors.New("graph: token endpoint returned no access_token")
	}
	g.access = tok.AccessToken
	if tok.RefreshToken != "" {
		g.sec.RefreshToken = tok.RefreshToken
	}
	if tok.ExpiresIn > 0 {
		g.expiry = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}
	return g.access, nil
}

func (g *graphClient) doJSON(ctx context.Context, method, path string, in, out any) error {
	tok, err := g.token(ctx)
	if err != nil {
		return err
	}
	var reader io.Reader
	if in != nil {
		buf, err := json.Marshal(in)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("graph: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("graph: %s %s: %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil && len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("graph: decode response: %w", err)
		}
	}
	return nil
}

// GraphTransport sends mail through Microsoft Graph. It creates a draft (which
// yields a server-side message id) and then sends it.
type GraphTransport struct {
	client *graphClient
}

// NewGraphTransport builds a Transport for kind "graph".
func NewGraphTransport(cfg Config) (*GraphTransport, error) {
	c, err := newGraphClient(cfg)
	if err != nil {
		return nil, err
	}
	return &GraphTransport{client: c}, nil
}

func (t *GraphTransport) Name() string { return "graph" }

type graphRecipient struct {
	EmailAddress struct {
		Address string `json:"address"`
	} `json:"emailAddress"`
}

func graphRecipients(list string) []graphRecipient {
	out := make([]graphRecipient, 0, 2)
	for _, part := range strings.Split(list, ",") {
		addr := strings.TrimSpace(part)
		if addr == "" {
			continue
		}
		var r graphRecipient
		r.EmailAddress.Address = addr
		out = append(out, r)
	}
	return out
}

func (t *GraphTransport) Send(ctx context.Context, m Outbound) (Sent, error) {
	to := graphRecipients(m.To)
	if len(to) == 0 {
		return Sent{}, errors.New("graph: send: empty To address")
	}
	msg := map[string]any{
		"subject": m.Subject,
		"body": map[string]string{
			"contentType": "Text",
			"content":     m.Body,
		},
		"toRecipients": to,
	}
	if replyTo := graphRecipients(m.ReplyTo); len(replyTo) > 0 {
		msg["replyTo"] = replyTo
	}
	var draft struct {
		ID string `json:"id"`
	}
	if err := t.client.doJSON(ctx, http.MethodPost, t.client.pathRoot()+"/messages", map[string]any{"message": msg}, &draft); err != nil {
		return Sent{}, err
	}
	if draft.ID == "" {
		return Sent{}, errors.New("graph: send: draft response had no id")
	}
	if err := t.client.doJSON(ctx, http.MethodPost, t.client.pathRoot()+"/messages/"+url.PathEscape(draft.ID)+"/send", nil, nil); err != nil {
		return Sent{}, err
	}
	return Sent{MessageID: draft.ID}, nil
}

// GraphSource fetches inbox mail through Microsoft Graph.
type GraphSource struct {
	client *graphClient
}

// NewGraphSource builds a Source for kind "graph".
func NewGraphSource(cfg Config) (*GraphSource, error) {
	c, err := newGraphClient(cfg)
	if err != nil {
		return nil, err
	}
	return &GraphSource{client: c}, nil
}

func (s *GraphSource) Name() string { return "graph" }

type graphMessage struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Body    struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	} `json:"body"`
	BodyPreview       string `json:"bodyPreview"`
	ReceivedDateTime  string `json:"receivedDateTime"`
	InternetMessageID string `json:"internetMessageId"`
	From              struct {
		EmailAddress struct {
			Address string `json:"address"`
		} `json:"emailAddress"`
	} `json:"from"`
	ToRecipients           []graphRecipient `json:"toRecipients"`
	InternetMessageHeaders []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"internetMessageHeaders"`
}

func (s *GraphSource) Fetch(ctx context.Context, since time.Time) ([]Inbound, error) {
	filter := "receivedDateTime ge " + since.UTC().Format(time.RFC3339)
	q := url.Values{}
	q.Set("$filter", filter)
	q.Set("$top", "50")
	q.Set("$select", "id,subject,body,bodyPreview,receivedDateTime,internetMessageId,from,toRecipients,internetMessageHeaders")
	q.Set("$orderby", "receivedDateTime desc")
	path := s.client.pathRoot() + "/mailFolders('inbox')/messages?" + q.Encode()
	var resp struct {
		Value []graphMessage `json:"value"`
	}
	if err := s.client.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]Inbound, 0, len(resp.Value))
	for _, m := range resp.Value {
		in := Inbound{
			From:      strings.TrimSpace(m.From.EmailAddress.Address),
			Subject:   m.Subject,
			Body:      graphBodyText(m),
			MessageID: strings.TrimSpace(m.InternetMessageID),
		}
		for _, r := range m.ToRecipients {
			if in.To == "" {
				in.To = r.EmailAddress.Address
			}
		}
		for _, h := range m.InternetMessageHeaders {
			switch strings.ToLower(h.Name) {
			case "in-reply-to":
				in.InReplyTo = strings.TrimSpace(h.Value)
			case "references":
				in.References = strings.Fields(h.Value)
			}
		}
		if ts := strings.TrimSpace(m.ReceivedDateTime); ts != "" {
			if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
				in.ReceivedAt = parsed
			}
		}
		out = append(out, in)
	}
	return out, nil
}

// graphBodyText returns the message body as plain text, preferring the text
// part and stripping tags from an HTML-only message.
func graphBodyText(m graphMessage) string {
	if strings.EqualFold(m.Body.ContentType, "html") {
		if stripped := stripHTMLTags(m.Body.Content); stripped != "" {
			return stripped
		}
	}
	if strings.TrimSpace(m.Body.Content) != "" {
		return m.Body.Content
	}
	return m.BodyPreview
}

// stripHTMLTags removes tags and decodes the handful of entities Graph emits.
func stripHTMLTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
			b.WriteRune(' ')
		case !inTag:
			b.WriteRune(r)
		}
	}
	out := b.String()
	out = strings.ReplaceAll(out, "&nbsp;", " ")
	out = strings.ReplaceAll(out, "&amp;", "&")
	out = strings.ReplaceAll(out, "&lt;", "<")
	out = strings.ReplaceAll(out, "&gt;", ">")
	out = strings.ReplaceAll(out, "&quot;", `"`)
	out = strings.ReplaceAll(out, "&#39;", "'")
	return strings.TrimSpace(out)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
