package mcp

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/term-llm/term-llm/internal/proxyprofile"
	"golang.org/x/net/http/httpguts"
)

var errProxyRedirect = errors.New("MCP proxy server refused redirect")

// refuseProxyRedirect disables redirect following for runtime proxy
// connections so a bearer credential can never follow a redirect.
func refuseProxyRedirect(*http.Request, []*http.Request) error {
	return errProxyRedirect
}

// proxyTransport injects the runtime proxy bearer credential only for the
// exact pinned endpoint and never forwards it to any other target.
type proxyTransport struct {
	base     http.RoundTripper
	endpoint *url.URL
	token    string
	host     string
}

func newProxyTransport(base http.RoundTripper, endpoint, token, host string) (*proxyTransport, error) {
	if base == nil {
		base = http.DefaultTransport
	}
	pinned, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse MCP proxy endpoint: %w", err)
	}
	if pinned.Opaque != "" || pinned.Hostname() == "" || (pinned.Scheme != "http" && pinned.Scheme != "https") {
		return nil, fmt.Errorf("MCP proxy endpoint must be an absolute HTTP(S) URL")
	}
	if pinned.User != nil {
		return nil, fmt.Errorf("MCP proxy endpoint must not include user information")
	}
	if !httpguts.ValidHeaderFieldValue(token) || strings.ContainsAny(token, " \t") {
		return nil, fmt.Errorf("MCP proxy credential is not a valid header value")
	}
	if host != "" && (pinned.Scheme != "http" || !loopbackEndpoint(pinned) || !proxyprofile.ValidPublicAuthority(host)) {
		return nil, fmt.Errorf("MCP proxy host is not a valid authority")
	}
	return &proxyTransport{base: base, endpoint: pinned, token: token, host: host}, nil
}

func (t *proxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil {
		return nil, fmt.Errorf("missing MCP proxy request URL")
	}
	clone := req.Clone(req.Context())
	deleteHeaderFold(clone.Header, "Host")
	clone.Host = clone.URL.Host
	deleteHeaderFold(clone.Header, "Authorization")
	if sameProxyEndpoint(clone.URL, t.endpoint) {
		if t.token != "" {
			if clone.Header == nil {
				clone.Header = make(http.Header)
			}
			clone.Header.Set("Authorization", "Bearer "+t.token)
		}
		clone.Host = t.endpoint.Host
		if t.host != "" {
			clone.Host = t.host
		}
	}
	return t.base.RoundTrip(clone)
}

func deleteHeaderFold(header http.Header, name string) {
	for key := range header {
		if strings.EqualFold(key, name) {
			delete(header, key)
		}
	}
}

func sameProxyEndpoint(a, b *url.URL) bool {
	return sameHeaderOrigin(a, b) && a.Opaque == "" && a.User == nil &&
		a.EscapedPath() == b.EscapedPath() && a.RawQuery == b.RawQuery && a.ForceQuery == b.ForceQuery
}
