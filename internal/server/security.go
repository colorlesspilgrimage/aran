package server

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

const permissionsPolicy = "camera=(), microphone=(), geolocation=()"

// securityHeaders sets defensive response headers on every response, including
// static UI files, error envelopes and the public approval-act HTML page. HSTS
// is only sent for TLS requests so local HTTP deployments keep working.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", permissionsPolicy)
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		if requestIsHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = strings.TrimSpace(proto[:i])
	}
	return strings.EqualFold(proto, "https")
}

// csrfGuard rejects cross-origin mutating requests that authenticate via the
// session cookie. Bearer-authenticated requests and server-to-server callbacks
// (the Stripe webhook, which carries no cookie) are not subject to browser
// cookie CSRF and are allowed through.
func (s *Server) csrfGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isMutatingMethod(r.Method) && usesCookieAuth(r) && !isStripeWebhookPath(r.URL.Path) {
			if !sameOriginRequest(r) {
				writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isMutatingMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// usesCookieAuth reports whether the request would authenticate through the
// session cookie. A bearer Authorization header takes precedence in
// authenticate(), so those requests are not cookie-authenticated.
func usesCookieAuth(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
		return false
	}
	c, err := r.Cookie(sessionCookieName)
	return err == nil && c.Value != ""
}

func isStripeWebhookPath(p string) bool {
	return strings.HasPrefix(p, "/api/webhooks/stripe/")
}

// sameOriginRequest allows requests with no Origin/Referer (curl, non-browser
// clients, tests) and requires the Origin (or Referer, when Origin is absent)
// host to match the request Host.
func sameOriginRequest(r *http.Request) bool {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		return originMatchesHost(origin, r)
	}
	if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		return originMatchesHost(ref, r)
	}
	return true
}

func originMatchesHost(raw string, r *http.Request) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	oHost := strings.ToLower(u.Hostname())
	oPort := u.Port()
	if oPort == "" {
		switch strings.ToLower(u.Scheme) {
		case "http":
			oPort = "80"
		case "https":
			oPort = "443"
		default:
			return false
		}
	}
	rHost, rPort, err := net.SplitHostPort(r.Host)
	if err != nil {
		rHost = r.Host
		rPort = ""
	}
	rHost = strings.ToLower(strings.TrimSuffix(rHost, "."))
	if rPort == "" {
		if requestIsHTTPS(r) {
			rPort = "443"
		} else {
			rPort = "80"
		}
	}
	return oHost == rHost && oPort == rPort
}
