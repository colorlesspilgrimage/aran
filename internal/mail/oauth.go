package mail

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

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

// oauthTokenSecret holds the token fields shared by the gmail and graph
// Config.Secret JSON payloads.
type oauthTokenSecret struct {
	AccessToken  string       `json:"access_token"`
	RefreshToken string       `json:"refresh_token"`
	ClientID     string       `json:"client_id"`
	ClientSecret string       `json:"client_secret"`
	Expiry       flexibleTime `json:"expiry"`
	TokenURL     string       `json:"token_url"`
}

// oauthTokenResponse is the token endpoint's success payload.
type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

// postOAuthToken posts an application/x-www-form-urlencoded token request and
// decodes the response. provider prefixes error messages ("graph: ...").
func postOAuthToken(ctx context.Context, client *http.Client, provider, tokenURL string, form url.Values) (oauthTokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthTokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return oauthTokenResponse{}, fmt.Errorf("%s: token request: %w", provider, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return oauthTokenResponse{}, fmt.Errorf("%s: token endpoint %d: %s", provider, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tok oauthTokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return oauthTokenResponse{}, fmt.Errorf("%s: decode token: %w", provider, err)
	}
	if tok.AccessToken == "" {
		return oauthTokenResponse{}, fmt.Errorf("%s: token endpoint returned no access_token", provider)
	}
	return tok, nil
}

// tokenExpiry returns the new expiry when the token response includes
// expires_in, otherwise it keeps the previous expiry.
func tokenExpiry(existing time.Time, expiresIn int) time.Time {
	if expiresIn <= 0 {
		return existing
	}
	return time.Now().Add(time.Duration(expiresIn) * time.Second)
}
