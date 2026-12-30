package providers

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const requestTimeout = 120 * time.Second

var blockedCIDRs = mustParseCIDRs(
	"0.0.0.0/8",     // "this" network
	"100.64.0.0/10", // carrier-grade NAT (includes some metadata endpoints)
	"192.0.0.0/24",  // IETF protocol assignments
	"198.18.0.0/15", // benchmarking
	"240.0.0.0/4",   // reserved
	"255.255.255.255/32",
	"::/128",    // unspecified
	"fc00::/7",  // unique local
	"fe80::/10", // link-local
	"ff00::/8",  // multicast
)

func mustParseCIDRs(raw ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(raw))
	for _, s := range raw {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			panic("providers: bad blocked CIDR " + s + ": " + err.Error())
		}
		out = append(out, n)
	}
	return out
}

// allowedIP reports whether ip may be dialed. Loopback is allowed only when the
// configured base URL itself is loopback (i.e. an explicitly local provider).
func allowedIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if ip.IsLoopback() {
		return allowLoopback
	}
	if ip.IsPrivate() {
		return false
	}
	for _, n := range blockedCIDRs {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

func isLoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// validateBaseURL enforces the scheme policy and rejects literal addresses that
// point at loopback/private/link-local/metadata ranges. Hostnames are checked
// again after DNS resolution in the dialer.
func validateBaseURL(raw, kind string) (*url.URL, bool, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, false, fmt.Errorf("providers: invalid base_url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, false, fmt.Errorf("providers: base_url must be absolute: %q", raw)
	}
	if u.User != nil {
		return nil, false, fmt.Errorf("providers: base_url must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, false, fmt.Errorf("providers: base_url must not contain query or fragment")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, false, fmt.Errorf("providers: base_url has no host")
	}
	allowLoopback := isLoopbackHost(host)

	switch scheme {
	case "https":
		// always allowed subject to address checks below
	case "http":
		if kind != KindOpenAICompat || !allowLoopback {
			return nil, false, fmt.Errorf("providers: https required for %s base_url (http allowed only for loopback openai_compat)", kind)
		}
	default:
		return nil, false, fmt.Errorf("providers: unsupported base_url scheme %q", u.Scheme)
	}
	u.Scheme = scheme

	switch host {
	case "metadata.google.internal", "metadata.google", "instance-data":
		return nil, false, fmt.Errorf("providers: blocked metadata host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if !allowedIP(ip, allowLoopback) {
			return nil, false, fmt.Errorf("providers: base_url host %s is not a permitted address", host)
		}
	}
	return u, allowLoopback, nil
}

type ssrfDialer struct {
	allowLoopback bool
	dialer        *net.Dialer
}

func (d *ssrfDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	allowed := make([]net.IP, 0, len(ips))
	for _, ip := range ips {
		if allowedIP(ip, d.allowLoopback) {
			allowed = append(allowed, ip)
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("providers: refusing to dial blocked address for host %q", host)
	}
	var lastErr error
	for _, ip := range allowed {
		conn, err := d.dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func newSSRFClient(allowLoopback bool) *http.Client {
	d := &ssrfDialer{
		allowLoopback: allowLoopback,
		dialer: &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		},
	}
	tr := &http.Transport{
		Proxy:                 nil, // never route through an env proxy that would bypass IP checks
		DialContext:           d.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   requestTimeout,
		// Do not follow redirects: a public URL must not be able to bounce us
		// to an internal address.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
