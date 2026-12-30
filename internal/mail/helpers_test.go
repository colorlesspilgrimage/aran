package mail

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

func secretJSON(s string) json.RawMessage { return json.RawMessage(s) }

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// basicAuth decodes an HTTP Basic Authorization header.
func basicAuth(header string) (user, pass string, ok bool) {
	const prefix = "Basic "
	if !strings.HasPrefix(header, prefix) {
		return "", "", false
	}
	raw, err := base64.StdEncoding.DecodeString(header[len(prefix):])
	if err != nil {
		return "", "", false
	}
	u, p, ok := strings.Cut(string(raw), ":")
	return u, p, ok
}
