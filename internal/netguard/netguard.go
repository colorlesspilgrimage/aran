// Package netguard provides SSRF-safe URL validation and outbound HTTP dialing
// for user- or org-configured targets.
package netguard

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

var blockedCIDRs = mustParseCIDRs(
	"0.0.0.0/8",          // "this" network
	"100.64.0.0/10",      // carrier-grade NAT (includes some metadata endpoints)
	"192.0.0.0/24",       // IETF protocol assignments
	"198.18.0.0/15",      // benchmarking
	"240.0.0.0/4",        // reserved
	"255.255.255.255/32", // broadcast
	"::/128",             // unspecified
	"fc00::/7",           // unique local
	"fe80::/10",          // link-local
	"ff00::/8",           // multicast
)

func mustParseCIDRs(raw ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(raw))
	for _, s := range raw {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			panic("netguard: bad blocked CIDR " + s + ": " + err.Error())
		}
		out = append(out, n)
	}
	return out
}

// AllowedIP reports whether ip may be dialed. Loopback is permitted only when
// allowLoopback is true.
func AllowedIP(ip net.IP, allowLoopback bool) bool {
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

// IsLoopbackHost reports whether host names or resolves syntactically to
// loopback (localhost or a loopback literal IP).
func IsLoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func isMetadataHost(host string) bool {
	switch host {
	case "metadata.google.internal", "metadata.google", "instance-data":
		return true
	}
	return false
}

// ParseURL validates that raw is an absolute http(s) URL with a host, no
// embedded credentials and no known metadata hostname. Literal IP addresses and
// hostnames that resolve to blocked ranges are rejected at dial time by the
// client returned from NewHTTPClient.
func ParseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("netguard: invalid url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("netguard: url must be absolute: %q", raw)
	}
	if u.User != nil {
		return nil, fmt.Errorf("netguard: url must not contain credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("netguard: unsupported url scheme %q", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("netguard: url has no host")
	}
	if isMetadataHost(host) {
		return nil, fmt.Errorf("netguard: blocked metadata host %q", host)
	}
	u.Scheme = scheme
	return u, nil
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
		if AllowedIP(ip, d.allowLoopback) {
			allowed = append(allowed, ip)
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("netguard: refusing to dial blocked address for host %q", host)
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

// NewHTTPClient returns an HTTP client that refuses to connect to loopback,
// private, link-local, multicast or metadata addresses after DNS resolution.
// It ignores environment proxies and never follows redirects, so a public URL
// cannot bounce the request to an internal address.
func NewHTTPClient(allowLoopback bool, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	d := &ssrfDialer{
		allowLoopback: allowLoopback,
		dialer: &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		},
	}
	tr := &http.Transport{
		Proxy:                 nil,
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
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
