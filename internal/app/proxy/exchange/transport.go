package exchange

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/term-llm/term-llm/internal/app/proxy/forwardhttp"
)

var ErrUnavailable = errors.New("credential exchange unavailable; check exchange configuration")

// Transport injects a freshly minted or cached bearer token on a cloned
// outbound request after admission and debug request-header capture. It fails
// closed on origin or binding mismatches and invalidates on upstream 401
// without retrying.
type Transport struct {
	Base        http.RoundTripper
	Source      *Source
	RouteOrigin string
	Header      string

	mu         sync.Mutex
	dispatched bool
	mintErr    error
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t == nil || t.Base == nil || t.Source == nil || t.RouteOrigin == "" || !strings.EqualFold(t.Header, "Authorization") {
		return nil, ErrUnavailable
	}
	if req == nil || req.URL == nil || req.URL.Scheme != "https" || req.URL.Host == "" || req.URL.User != nil {
		return nil, ErrUnavailable
	}
	origin, err := forwardhttp.Origin(req.URL.Scheme + "://" + req.URL.Host)
	allowedOrigin, allowedErr := forwardhttp.Origin(t.Source.AllowedOrigin())
	if err != nil || allowedErr != nil || origin != t.RouteOrigin || origin != allowedOrigin {
		return nil, ErrUnavailable
	}
	if req.Host != "" {
		hostOrigin, hostErr := forwardhttp.Origin("https://" + req.Host)
		if hostErr != nil || hostOrigin != allowedOrigin {
			return nil, ErrUnavailable
		}
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	tok, err := t.Source.Token(req.Context())
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			t.mu.Lock()
			t.mintErr = errors.New("token endpoint timed out")
			t.mu.Unlock()
		}
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		t.mu.Lock()
		t.mintErr = err
		t.mu.Unlock()
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if tok == "" {
		return nil, ErrUnavailable
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	cloned := req.Clone(req.Context())
	stripAuthorization(cloned.Header)
	// Keep the original map for trailers populated while the request is read.
	if !stripAuthorization(cloned.Trailer) {
		cloned.Trailer = req.Trailer
	}
	cloned.Header.Set("Authorization", "Bearer "+tok)
	t.mu.Lock()
	t.dispatched = true
	t.mu.Unlock()
	resp, err := t.Base.RoundTrip(cloned)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		t.Source.Invalidate(tok)
	}
	// Prevent reflected credentials in e.g. request IDs or authentication
	// challenges from reaching either the client or the debug capture.
	redactHeaders(resp.Header, tok)
	redactHeaders(resp.Trailer, tok)
	if resp.Body != nil && resp.Body != http.NoBody && resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body = &trailerRedactor{resp.Body, resp, tok}
	}
	return resp, nil
}

func (t *Transport) Dispatched() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dispatched
}

func (t *Transport) MintError() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.mintErr
}

// CheckError returns a safe operator-facing message when RoundTrip failed before
// reaching the upstream.
func (t *Transport) CheckError(local bool) (message string, outcomeOnly, forceLocal, failed bool) {
	if t == nil || t.Dispatched() {
		return "", false, false, false
	}
	if err := t.MintError(); err != nil {
		return "Credential exchange failed: " + err.Error(), true, false, true
	}
	if !local {
		return "Credential exchange unavailable; check exchange configuration", false, true, true
	}
	return "", false, false, false
}

// OutboundHeaders copies static and client-slot headers without the empty
// placeholder reserved for an exchanged header.
func OutboundHeaders(fixed http.Header, values map[string]string, exchangeHeader string) http.Header {
	headers := forwardhttp.WithClientValues(fixed, values)
	if exchangeHeader != "" && headers.Values(exchangeHeader) != nil {
		headers = headers.Clone()
		headers.Del(exchangeHeader)
	}
	return headers
}

func RedactToken(s, token string) string {
	if token == "" || s == "" {
		return s
	}
	s = strings.ReplaceAll(s, token, "[redacted]")
	if escaped := url.PathEscape(token); escaped != token {
		s = strings.ReplaceAll(s, escaped, "[redacted]")
	}
	if escaped := url.QueryEscape(token); escaped != token {
		s = strings.ReplaceAll(s, escaped, "[redacted]")
	}
	return s
}

func stripAuthorization(h http.Header) bool {
	removed := false
	for k := range h {
		if strings.EqualFold(k, "Authorization") {
			delete(h, k)
			removed = true
		}
	}
	return removed
}

func redactHeaders(h http.Header, token string) {
	for name, values := range h {
		if RedactToken(name, token) != name {
			delete(h, name)
			continue
		}
		for i, value := range values {
			values[i] = RedactToken(value, token)
		}
	}
}

type trailerRedactor struct {
	io.ReadCloser
	resp  *http.Response
	token string
}

func (r *trailerRedactor) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err == io.EOF {
		redactHeaders(r.resp.Trailer, r.token)
	}
	return n, err
}
