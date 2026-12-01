package proxyclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"
)

const claudeNativeModelsPath = "/v1/models"

// NewClaudeNativeModelClient enables read-only model discovery through the
// already granted native route. It doesn't read or create a local Claude
// profile and never sends requests directly to Anthropic.
func NewClaudeNativeModelClient(ctx context.Context, root, token string) (*http.Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	bootstrap, err := claudeNativePolicy.fetchBootstrap(ctx, root, token)
	if err != nil {
		return nil, err
	}
	if bootstrap.claudeAccess.placeholder == "" {
		return nil, errors.New("Claude proxy model catalog requires a shared sign-in")
	}
	proxyURL, err := url.Parse(bootstrap.ProxyURL)
	if err != nil {
		return nil, errors.New("Claude proxy model catalog has an invalid tunnel URL")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(bootstrap.CAPEM) {
		return nil, errors.New("Claude proxy model catalog has an invalid tunnel CA")
	}
	return newClaudeNativeModelClient(proxyURL, bootstrap.Route, token, roots, nil, bootstrap.claudeAccess.placeholder), nil
}

func newClaudeNativeModelClient(proxyURL *url.URL, route, token string, tunnelRoots, outerRoots *x509.CertPool, placeholder string) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	// A nil outerRoots uses system trust; the scoped CA is only for the inner
	// handshake. tls.Dialer applies the dialer's timeout to both TCP and TLS.
	outerTLS := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{RootCAs: outerRoots, MinVersion: tls.VersionTLS12}}
	transport := &http.Transport{
		Proxy:                  http.ProxyURL(proxyURL),
		ProxyConnectHeader:     http.Header{"Proxy-Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte(route+":"+token))}},
		DialContext:            dialer.DialContext,
		DialTLSContext:         outerTLS.DialContext,
		TLSClientConfig:        &tls.Config{RootCAs: tunnelRoots, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  15 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		IdleConnTimeout:        30 * time.Second,
	}
	return &http.Client{
		Transport:     &claudeNativeModelTransport{transport: transport, placeholder: placeholder},
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type claudeNativeModelTransport struct {
	transport   *http.Transport
	placeholder string
}

func (t *claudeNativeModelTransport) CloseIdleConnections() {
	t.transport.CloseIdleConnections()
}

func (t *claudeNativeModelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !validClaudeNativeModelRequest(req) {
		if req != nil && req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errors.New("Claude proxy model catalog requires a bodyless GET https://api.anthropic.com/v1/models")
	}
	version := req.Header.Values("Anthropic-Version")
	agent := req.Header.Values("User-Agent")
	if !validClaudeModelHeader(version) || (len(agent) != 0 && !validClaudeModelHeader(agent)) {
		return nil, errors.New("Claude proxy model catalog request headers are invalid")
	}
	// Build a fresh wire request so only the validated query and allowlisted
	// headers can cross the tunnel. In particular, never forward caller auth.
	out := (&http.Request{
		Method: http.MethodGet,
		URL:    &url.URL{Scheme: "https", Host: claudeNativeAPIHost, Path: claudeNativeModelsPath, RawQuery: req.URL.RawQuery, ForceQuery: req.URL.ForceQuery},
		Header: http.Header{
			"Accept":               {"application/json"},
			"Anthropic-Version":    {version[0]},
			"Authorization":        {"Bearer " + t.placeholder},
			"X-Term-Llm-Proxy-App": {"term-llm"},
		},
		Cancel: req.Cancel,
	}).WithContext(req.Context())
	if len(agent) != 0 {
		out.Header.Set("User-Agent", agent[0])
	}
	resp, err := t.transport.RoundTrip(out)
	if err != nil {
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		// A tunnel error can be controlled by the proxy and may contain
		// credentials. Don't expose it in command diagnostics.
		return nil, errors.New("Claude proxy model catalog request failed")
	}
	return resp, nil
}

func validClaudeNativeModelRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodGet || req.RequestURI != "" ||
		(req.Body != nil && req.Body != http.NoBody) || req.ContentLength != 0 ||
		len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 {
		return false
	}
	u := req.URL
	if u.Scheme != "https" || u.Host != claudeNativeAPIHost || (req.Host != "" && req.Host != claudeNativeAPIHost) ||
		u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawFragment != "" ||
		u.Path != claudeNativeModelsPath || (u.RawPath != "" && u.RawPath != claudeNativeModelsPath) {
		return false
	}
	// RawQuery is written as-is into the HTTP request line. Allow encoded
	// pagination cursors, but not raw whitespace, controls or fragments.
	if strings.IndexFunc(u.RawQuery, func(r rune) bool { return r <= ' ' || r > '~' || r == '#' }) >= 0 {
		return false
	}
	_, err := url.QueryUnescape(u.RawQuery)
	return err == nil
}

func validClaudeModelHeader(values []string) bool {
	return len(values) == 1 && strings.TrimSpace(values[0]) != "" && httpguts.ValidHeaderFieldValue(values[0])
}
