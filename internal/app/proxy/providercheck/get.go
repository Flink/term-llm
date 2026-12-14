package providercheck

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Get reports only HTTP status and time to response headers. The caller has
// already resolved the allowed relative path against the compiled destination.
// Use RoundTrip directly: never follow redirects or expose a response body.
func Get(ctx context.Context, t Target) Result {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result := Result{Route: t.Route}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL.String(), nil)
	if err != nil {
		result.Local = true
		result.Message = "Could not build the GET request"
		return result
	}
	req.Header = t.Header.Clone()
	start := time.Now()
	resp, err := t.Transport.RoundTrip(req)
	result.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		result.Local = ctx.Err() == context.Canceled
		result.Message = "Could not reach the upstream"
		if ctx.Err() == context.DeadlineExceeded {
			result.Message = "Timed out waiting for the upstream"
		}
		return result
	}
	resp.Body.Close()
	result.Status = resp.StatusCode
	result.OK = resp.StatusCode >= 200 && resp.StatusCode < 300
	result.Message = fmt.Sprintf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		result.Message += " (redirects are not followed)"
	}
	return result
}
