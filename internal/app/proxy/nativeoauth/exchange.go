package nativeoauth

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

	"github.com/term-llm/term-llm/internal/providerhttp"
)

const MaxBody = 64 << 10

type ExchangeKind int

const (
	Enrollment ExchangeKind = iota
	GoogleRefresh
	ClaudeRefresh
)

// ExchangeError contains only safe diagnostics, never issuer text or credentials.
type ExchangeError struct {
	Reason       Failure
	Status       int
	Retry        time.Duration
	InvalidGrant bool
}

func (e ExchangeError) Error() string { return e.Reason.Error() }

// Exchange sends exactly one OAuth request. The caller owns validation and
// custody of the successful reply. Never follow redirects or replay a grant.
func Exchange(ctx context.Context, transport http.RoundTripper, kind ExchangeKind, endpoint, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, io.NopCloser(bytes.NewReader(body)))
	if err != nil {
		return nil, ExchangeError{Reason: Network}
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")
	req.ContentLength = int64(len(body))
	resp, err := transport.RoundTrip(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return nil, ExchangeError{Reason: Network}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Encoding") != "" {
		return nil, classifyRejection(kind, resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return nil, ExchangeError{Reason: Network, Status: resp.StatusCode}
	}
	if len(data) > MaxBody {
		return nil, ExchangeError{Reason: Unavailable, Status: resp.StatusCode}
	}
	return data, nil
}

func classifyRejection(kind ExchangeKind, resp *http.Response) ExchangeError {
	e := ExchangeError{Reason: Unavailable, Status: resp.StatusCode}
	if reason := TransientStatus(e.Status); reason != "" {
		e.Reason = reason
	}
	if kind != ClaudeRefresh {
		return e
	}
	e.Retry, _ = providerhttp.ParseRetryAfter(resp.Header, time.Now())
	// Only inspect a bounded, unambiguous JSON object for Claude's logout signal.
	if (e.Status == 400 || e.Status == 401) && resp.Header.Get("Content-Encoding") == "" {
		data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
		if err == nil && len(data) <= MaxBody {
			payload, err := Parse("application/json", data)
			e.InvalidGrant = err == nil && payload.Value("error") == "invalid_grant"
		}
	}
	return e
}

// Retryable applies only to refresh grants, never to enrollment codes.
func (e ExchangeError) Retryable(claude bool) bool {
	if claude {
		return !e.InvalidGrant
	}
	return e.Reason == Network || TransientStatus(e.Status) != ""
}
