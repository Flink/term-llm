package mcp

import (
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/term-llm/term-llm/internal/proxyprofile"
)

// headerTransport scopes all configured headers to the configured MCP origin.
// The SDK shares this transport across streamable requests and SSE streams.
// Do not rely on net/http's redirect filtering: it does not recognize arbitrary
// API-key headers, and injecting headers in RoundTrip bypasses that filtering.
type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
	origin  *url.URL
}

func newHeaderTransport(base http.RoundTripper, headers map[string]string, endpoint string) (*headerTransport, error) {
	origin, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse MCP header origin: %w", err)
	}
	if origin.Hostname() == "" || (origin.Scheme != "http" && origin.Scheme != "https") {
		return nil, fmt.Errorf("MCP header origin must be an absolute HTTP(S) URL")
	}
	seenHost := false
	for key, value := range headers {
		if !strings.EqualFold(key, "Host") {
			continue
		}
		if !loopbackEndpoint(origin) {
			return nil, fmt.Errorf("MCP Host override requires a loopback URL")
		}
		if seenHost || !proxyprofile.ValidHostAuthority(value) {
			return nil, fmt.Errorf("invalid or duplicate MCP Host header")
		}
		seenHost = true
	}
	if base == nil {
		base = http.DefaultTransport
	}
	return &headerTransport{base: base, headers: maps.Clone(headers), origin: origin}, nil
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil {
		return nil, fmt.Errorf("missing MCP request URL")
	}
	req = req.Clone(req.Context())
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	// Compare the configured endpoint, not the previous hop or first request:
	// alternate endpoints and reconnects must obey the same credential boundary.
	// Effective ports preserve same-origin default-port redirects without allowing
	// other ports or TLS downgrades to receive configured credentials.
	sameOrigin := sameHeaderOrigin(req.URL, t.origin)
	for k, v := range t.headers {
		// Strip redirect-inherited copies, including noncanonical map keys.
		deleteHeaderFold(req.Header, k)
		// Go writes the HTTP authority from Request.Host, not Header.
		// Leave URL untouched: the connection still goes to the tunnel.
		if strings.EqualFold(k, "Host") {
			req.Host = req.URL.Host
			if sameOrigin {
				req.Host = v
			}
			continue
		}
		if sameOrigin {
			req.Header.Set(k, v)
		}
	}
	return t.base.RoundTrip(req)
}

func sameHeaderOrigin(a, b *url.URL) bool {
	return a != nil && b != nil && strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) && headerOriginPort(a) == headerOriginPort(b)
}

func headerOriginPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func loopbackEndpoint(u *url.URL) bool {
	return strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback()
}
