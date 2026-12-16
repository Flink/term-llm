package mcpbridge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/term-llm/term-llm/internal/app/proxy/copybuf"
	"github.com/term-llm/term-llm/internal/app/proxy/forwardhttp"
	"golang.org/x/net/http/httpguts"
)

const (
	forwardDefaultRequestTimeout = 15 * time.Minute
	forwardDefaultMaxConcurrent  = 64
	forwardDeleteUpstreamTimeout = 10 * time.Second
)

var errForwardCanceled = errors.New("mcp forward canceled")

type forwardCallerRouteKey struct {
	server string
	caller string
}

type forwardActiveRequest struct {
	binding  Binding
	cancel   context.CancelCauseFunc
	canceled bool
}

// Forwarder relays authenticated Streamable HTTP MCP traffic (POST and owned
// session DELETE) to pinned HTTPS upstream endpoints with bounded opaque
// session handles, strict header/response sanitization and active cancellation.
type Forwarder struct {
	baseClient    *http.Client
	maxBody       int64
	timeout       time.Duration
	maxConcurrent int
	maxPerCaller  int
	copyBuffers   *copybuf.Pool

	maxSessionsGlobal    int
	maxSessionsPerCaller int
	sessionIdleTTL       time.Duration
	now                  func() time.Time

	mu             sync.Mutex
	nextID         uint64
	active         map[uint64]*forwardActiveRequest
	perCallerCount map[forwardCallerRouteKey]int
	sessions       map[string]*forwardSessionEntry
	byUpstream     map[forwardUpstreamSessionKey]string
	callerSessions map[string]int
}

func forwardRefuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// NewForwarder constructs a bounded Streamable HTTP forwarder. Outbound calls
// dynamically delegate to client.Transport while always disabling cookies and
// refusing redirects.
func NewForwarder(client *http.Client, maxBody int64, timeout time.Duration, maxConcurrent int) *Forwarder {
	if maxBody <= 0 || maxBody > forwardMaxBodyBytes {
		maxBody = forwardMaxBodyBytes
	}
	if timeout <= 0 {
		timeout = forwardDefaultRequestTimeout
	}
	if maxConcurrent <= 0 {
		maxConcurrent = forwardDefaultMaxConcurrent
	}
	maxPerCaller := min(maxConcurrent, max(4, maxConcurrent/4))

	return &Forwarder{
		baseClient:           client,
		maxBody:              maxBody,
		timeout:              timeout,
		maxConcurrent:        maxConcurrent,
		maxPerCaller:         maxPerCaller,
		copyBuffers:          copybuf.New(maxConcurrent),
		maxSessionsGlobal:    forwardDefaultMaxSessionsGlobal,
		maxSessionsPerCaller: forwardDefaultMaxSessionsPerCaller,
		sessionIdleTTL:       forwardDefaultSessionIdleTTL,
		active:               make(map[uint64]*forwardActiveRequest),
		perCallerCount:       make(map[forwardCallerRouteKey]int),
		sessions:             make(map[string]*forwardSessionEntry),
		byUpstream:           make(map[forwardUpstreamSessionKey]string),
		callerSessions:       make(map[string]int),
	}
}

func (f *Forwarder) doUpstream(req *http.Request) (*http.Response, error) {
	var timeout time.Duration
	var transport http.RoundTripper
	if f.baseClient != nil {
		timeout = f.baseClient.Timeout
		transport = f.baseClient.Transport
	}
	c := http.Client{
		Transport:     transport,
		CheckRedirect: forwardRefuseRedirect,
		Jar:           nil,
		Timeout:       timeout,
	}
	return c.Do(req)
}

// Cancel invalidates matching opaque session handles and cancels active
// requests and SSE streams matching server and caller. An empty server or
// caller acts as a wildcard. Cancel is nonblocking and invokes no hooks.
func (f *Forwarder) Cancel(server, caller string) {
	if f == nil {
		return
	}
	var cancels []context.CancelCauseFunc
	f.mu.Lock()
	f.cancelSessionsLocked(server, caller)
	for _, act := range f.active {
		if forwardMatchesScope(act.binding, server, caller) {
			act.canceled = true
			cancels = append(cancels, act.cancel)
		}
	}
	f.mu.Unlock()

	for _, cancel := range cancels {
		cancel(errForwardCanceled)
	}
}

// Serve handles one authenticated and authorized MCP Streamable HTTP request.
// h.Record is invoked exactly once on completion, outside Forwarder's mutex.
func (f *Forwarder) Serve(w http.ResponseWriter, r *http.Request, b Binding, h Hooks) {
	iso := forwardhttp.IsolateRelayResponse(w)
	stats := &forwardhttp.ResponseStats{ResponseWriter: iso}
	defer func() {
		if h.Record != nil {
			h.Record(stats.Status, stats.Bytes)
		}
	}()

	if f == nil {
		forwardWriteJSONError(stats, http.StatusServiceUnavailable, "unavailable", "forwarder unavailable")
		return
	}

	switch r.Method {
	case http.MethodPost:
		f.servePOST(stats, w, r, b, h)
	case http.MethodDelete:
		f.serveDELETE(stats, r, b, h)
	default:
		stats.Header().Set("Allow", "POST, DELETE")
		forwardWriteJSONError(stats, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
}

func (f *Forwarder) admitActive(parent context.Context, b Binding) (uint64, context.Context, func(), bool) {
	key := forwardCallerRouteKey{server: b.Server, caller: b.Caller}

	f.mu.Lock()
	if len(f.active) >= f.maxConcurrent || f.perCallerCount[key] >= f.maxPerCaller {
		f.mu.Unlock()
		return 0, nil, nil, false
	}
	timeoutCtx, timeoutCancel := context.WithTimeout(parent, f.timeout)
	reqCtx, reqCancel := context.WithCancelCause(timeoutCtx)
	f.nextID++
	id := f.nextID
	f.active[id] = &forwardActiveRequest{binding: b, cancel: reqCancel}
	f.perCallerCount[key]++
	f.mu.Unlock()

	cleanup := func() {
		f.mu.Lock()
		delete(f.active, id)
		if n := f.perCallerCount[key]; n <= 1 {
			delete(f.perCallerCount, key)
		} else {
			f.perCallerCount[key] = n - 1
		}
		f.mu.Unlock()
		reqCancel(nil)
		timeoutCancel()
	}
	return id, reqCtx, cleanup, true
}

func (f *Forwarder) isActiveCanceled(id uint64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	act, ok := f.active[id]
	return !ok || act.canceled
}

func (f *Forwarder) acquireAndValidate(ctx context.Context, activeID uint64, b Binding, h Hooks) (Target, int, string, string) {
	if h.Valid != nil && !h.Valid(b) {
		return Target{}, http.StatusForbidden, "access_revoked", "access no longer valid"
	}
	if h.Acquire == nil {
		return Target{}, http.StatusServiceUnavailable, "upstream_unavailable", "upstream authorization unavailable"
	}
	target, err := h.Acquire(ctx)
	if err != nil {
		return Target{}, http.StatusServiceUnavailable, "upstream_unavailable", "upstream authorization unavailable"
	}
	if target.Binding != b || target.AccessToken == "" || !httpguts.ValidHeaderFieldValue(target.AccessToken) {
		return Target{}, http.StatusServiceUnavailable, "upstream_unavailable", "upstream target unavailable"
	}
	if _, ok := forwardParseTargetResource(target.Resource); !ok {
		return Target{}, http.StatusServiceUnavailable, "upstream_unavailable", "upstream resource unavailable"
	}
	if h.Valid != nil && !h.Valid(b) {
		return Target{}, http.StatusForbidden, "access_revoked", "access no longer valid"
	}
	if ctx.Err() != nil || f.isActiveCanceled(activeID) {
		return Target{}, http.StatusServiceUnavailable, "request_canceled", "request canceled"
	}
	return target, 0, "", ""
}

func (f *Forwarder) servePOST(stats *forwardhttp.ResponseStats, rawW http.ResponseWriter, r *http.Request, b Binding, h Hooks) {
	parsed, status, code, msg := forwardBuildOutboundHeaders(r.Header, true)
	if status != 0 {
		forwardWriteJSONError(stats, status, code, msg)
		return
	}
	if r.ContentLength > f.maxBody {
		forwardWriteJSONError(stats, http.StatusRequestEntityTooLarge, "body_too_large", "request body too large")
		return
	}

	activeID, reqCtx, cleanup, ok := f.admitActive(r.Context(), b)
	if !ok {
		forwardWriteJSONError(stats, http.StatusServiceUnavailable, "capacity_exceeded", "mcp concurrency limit reached")
		return
	}
	defer cleanup()

	if h.Valid != nil && !h.Valid(b) {
		forwardWriteJSONError(stats, http.StatusForbidden, "access_revoked", "access no longer valid")
		return
	}

	var reqUpstreamID string
	if parsed.hasSessionHandle {
		uid, found := f.lookupSession(parsed.sessionHandle, b)
		if !found {
			forwardWriteJSONError(stats, http.StatusNotFound, "session_not_found", "unknown or expired session")
			return
		}
		reqUpstreamID = uid
		parsed.outbound.Set("Mcp-Session-Id", uid)
	}

	bodyBytes, status, code, msg := forwardReadBoundedBody(rawW, r, reqCtx, f.maxBody)
	if status != 0 {
		if status == http.StatusServiceUnavailable && h.Valid != nil && !h.Valid(b) {
			forwardWriteJSONError(stats, http.StatusForbidden, "access_revoked", "access no longer valid")
			return
		}
		forwardWriteJSONError(stats, status, code, msg)
		return
	}
	// A transport may still be sending the body after it returns headers.
	// Clear only under the body's lock, including early exits before dispatch.
	body := newForwardNonReplayBody(bodyBytes)
	defer body.Close()

	target, status, code, msg := f.acquireAndValidate(reqCtx, activeID, b, h)
	if status != 0 {
		forwardWriteJSONError(stats, status, code, msg)
		return
	}

	if parsed.hasSessionHandle {
		uid, found := f.lookupSession(parsed.sessionHandle, b)
		if !found || uid != reqUpstreamID {
			if h.Valid != nil && !h.Valid(b) {
				forwardWriteJSONError(stats, http.StatusForbidden, "access_revoked", "access no longer valid")
				return
			}
			forwardWriteJSONError(stats, http.StatusNotFound, "session_not_found", "unknown or expired session")
			return
		}
	}

	outReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, target.Resource, body)
	if err != nil {
		_ = body.Close()
		forwardWriteJSONError(stats, http.StatusServiceUnavailable, "upstream_unavailable", "invalid upstream request")
		return
	}
	outReq.ContentLength = int64(len(bodyBytes))
	outReq.GetBody = nil
	outReq.Trailer = nil
	outReq.Header = parsed.outbound
	outReq.Header.Set("Authorization", "Bearer "+target.AccessToken)

	resp, err := f.doUpstream(outReq)
	if err != nil {
		if context.Cause(reqCtx) == errForwardCanceled {
			if h.Valid != nil && !h.Valid(b) {
				forwardWriteJSONError(stats, http.StatusForbidden, "access_revoked", "access no longer valid")
				return
			}
			forwardWriteJSONError(stats, http.StatusServiceUnavailable, "request_canceled", "request canceled")
			return
		}
		forwardWriteJSONError(stats, http.StatusBadGateway, "upstream_error", "upstream request failed; outcome may be unknown")
		return
	}
	defer resp.Body.Close()
	stopClose := context.AfterFunc(reqCtx, func() { _ = resp.Body.Close() })
	defer stopClose()

	f.writeUpstreamResponse(stats, rawW, reqCtx, activeID, b, h, target, parsed.sessionHandle, reqUpstreamID, resp)
}

func (f *Forwarder) rejectUpstreamStatus(
	stats *forwardhttp.ResponseStats,
	b Binding,
	h Hooks,
	target Target,
	reqHandle string,
	reqUpstreamID string,
	resp *http.Response,
) bool {
	if resp.StatusCode == http.StatusUnauthorized {
		if h.Rejected != nil {
			h.Rejected(target)
		}
		forwardWriteJSONError(stats, http.StatusServiceUnavailable, "upstream_auth_rejected", "upstream rejected authorization")
		return true
	}
	if resp.StatusCode >= 300 && resp.StatusCode <= 399 {
		forwardWriteJSONError(stats, http.StatusBadGateway, "upstream_redirect_refused", "upstream redirect refused")
		return true
	}
	if resp.StatusCode == http.StatusForbidden && forwardHasInsufficientScope(resp.Header.Values("WWW-Authenticate")) {
		forwardWriteJSONError(stats, http.StatusForbidden, "upstream_insufficient_scope", "upstream rejected request due to insufficient scope")
		return true
	}
	if resp.StatusCode == http.StatusNotFound && reqHandle != "" {
		f.retireSessionIfMatches(reqHandle, b, reqUpstreamID)
	}
	return false
}

func (f *Forwarder) writeUpstreamResponse(
	stats *forwardhttp.ResponseStats,
	rawW http.ResponseWriter,
	reqCtx context.Context,
	activeID uint64,
	b Binding,
	h Hooks,
	target Target,
	reqHandle string,
	reqUpstreamID string,
	resp *http.Response,
) {
	if f.rejectUpstreamStatus(stats, b, h, target, reqHandle, reqUpstreamID, resp) {
		return
	}

	if h.Valid != nil && !h.Valid(b) {
		forwardWriteJSONError(stats, http.StatusForbidden, "access_revoked", "access no longer valid")
		return
	}
	if reqCtx.Err() != nil || f.isActiveCanceled(activeID) {
		forwardWriteJSONError(stats, http.StatusServiceUnavailable, "request_canceled", "request canceled")
		return
	}

	canonicalResource := forwardCanonicalResource(target.Resource)
	outHandle, status, code, msg := f.resolveResponseSession(activeID, b, h, canonicalResource, reqHandle, reqUpstreamID, resp)
	if status != 0 {
		forwardWriteJSONError(stats, status, code, msg)
		return
	}

	rawRC := http.NewResponseController(rawW)
	releaseWrite := forwardBindWriteDeadline(rawRC, reqCtx)
	defer releaseWrite()

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		forwardSetCommonResponseHeaders(stats.Header(), outHandle, resp, target.AccessToken)
		stats.WriteHeader(resp.StatusCode)
		f.touchResponseSessions(b, reqHandle, outHandle)
		return
	}

	mediaType, normalizedCT, safe := forwardSanitizeContentType(resp.Header.Get("Content-Type"), resp.StatusCode, target.AccessToken)
	if !safe {
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			forwardWriteJSONError(stats, http.StatusBadGateway, "unsupported_content_type", "unsupported upstream content type")
			return
		}
		forwardCopyRetryAfter(stats.Header(), resp, target.AccessToken)
		forwardWriteJSONError(stats, resp.StatusCode, "upstream_error", "upstream returned an error")
		return
	}

	stats.Header().Set("Content-Type", normalizedCT)
	forwardSetCommonResponseHeaders(stats.Header(), outHandle, resp, target.AccessToken)
	forwardCopyRetryAfter(stats.Header(), resp, target.AccessToken)

	isSSE := mediaType == "text/event-stream"
	if !isSSE && resp.StatusCode >= 200 && resp.StatusCode < 300 && resp.ContentLength >= 0 {
		stats.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}

	stats.WriteHeader(resp.StatusCode)
	if isSSE {
		if err := rawRC.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return
		}
		f.copyStream(stats, rawRC, resp.Body, reqCtx, true, 0)
	} else {
		var limit int64
		if resp.StatusCode >= 400 {
			limit = forwardMaxErrorResponseBytes
		}
		f.copyStream(stats, rawRC, resp.Body, reqCtx, false, limit)
	}

	f.touchResponseSessions(b, reqHandle, outHandle)
}

func (f *Forwarder) touchResponseSessions(b Binding, reqHandle, outHandle string) {
	f.touchSession(reqHandle, b)
	if outHandle != "" && outHandle != reqHandle {
		f.touchSession(outHandle, b)
	}
}

func (f *Forwarder) resolveResponseSession(
	activeID uint64,
	b Binding,
	h Hooks,
	canonicalResource string,
	reqHandle string,
	reqUpstreamID string,
	resp *http.Response,
) (string, int, string, string) {
	vals := resp.Header.Values("Mcp-Session-Id")
	if len(vals) == 0 {
		return "", 0, "", ""
	}
	if len(vals) > 1 || !forwardValidSessionID(vals[0]) {
		return "", http.StatusBadGateway, "invalid_upstream_session", "invalid upstream session header"
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, "", ""
	}
	respUpstreamID := vals[0]
	if reqUpstreamID != "" {
		if respUpstreamID != reqUpstreamID {
			return "", http.StatusBadGateway, "invalid_upstream_session", "unexpected upstream session change"
		}
		return reqHandle, 0, "", ""
	}
	handle, err := f.mapUpstreamSession(activeID, b, canonicalResource, respUpstreamID)
	if err == nil {
		return handle, 0, "", ""
	}
	switch {
	case errors.Is(err, errForwardSessionCanceled):
		if h.Valid != nil && !h.Valid(b) {
			return "", http.StatusForbidden, "access_revoked", "access no longer valid"
		}
		return "", http.StatusServiceUnavailable, "request_canceled", "request canceled"
	case errors.Is(err, errForwardSessionCollision):
		return "", http.StatusBadGateway, "session_collision", "upstream session collision"
	case errors.Is(err, errForwardSessionLimit):
		return "", http.StatusServiceUnavailable, "session_limit", "mcp session limit reached"
	default:
		return "", http.StatusServiceUnavailable, "session_unavailable", "could not allocate session"
	}
}

func forwardSetCommonResponseHeaders(dst http.Header, outHandle string, resp *http.Response, token string) {
	if outHandle != "" {
		dst.Set("Mcp-Session-Id", outHandle)
	}
	if ver, ok := forwardSafeResponseHeader(resp.Header.Values("Mcp-Protocol-Version"), forwardMaxProtocolVersionBytes, token); ok {
		dst.Set("Mcp-Protocol-Version", ver)
	}
}

func forwardCopyRetryAfter(dst http.Header, resp *http.Response, token string) {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
		return
	}
	if ra, ok := forwardSafeResponseHeader(resp.Header.Values("Retry-After"), forwardMaxRetryAfterBytes, token); ok {
		dst.Set("Retry-After", ra)
	}
}

func (f *Forwarder) copyStream(w io.Writer, rc *http.ResponseController, src io.Reader, ctx context.Context, flushEach bool, limit int64) {
	buf := f.copyBuffers.Get()
	defer f.copyBuffers.Put(buf)

	var copied int64
	for {
		readBuf := buf
		if limit > 0 {
			rem := limit - copied
			if rem <= 0 {
				return
			}
			if int64(len(readBuf)) > rem {
				readBuf = readBuf[:rem]
			}
		}
		n, rerr := src.Read(readBuf)
		if n > 0 {
			if ctx.Err() != nil {
				return
			}
			wn, werr := w.Write(readBuf[:n])
			copied += int64(wn)
			if flushEach {
				if ferr := rc.Flush(); ferr != nil && !errors.Is(ferr, http.ErrNotSupported) {
					return
				}
			}
			if werr != nil || wn != n {
				return
			}
		}
		if rerr != nil {
			return
		}
	}
}

func (f *Forwarder) serveDELETE(stats *forwardhttp.ResponseStats, r *http.Request, b Binding, h Hooks) {
	parsed, status, code, msg := forwardBuildOutboundHeaders(r.Header, false)
	if status != 0 {
		forwardWriteJSONError(stats, status, code, msg)
		return
	}
	if !parsed.hasSessionHandle {
		forwardWriteJSONError(stats, http.StatusBadRequest, "missing_session_header", "Mcp-Session-Id header is required")
		return
	}

	activeID, reqCtx, cleanup, ok := f.admitActive(r.Context(), b)
	if !ok {
		forwardWriteJSONError(stats, http.StatusServiceUnavailable, "capacity_exceeded", "mcp concurrency limit reached")
		return
	}
	defer cleanup()

	if h.Valid != nil && !h.Valid(b) {
		forwardWriteJSONError(stats, http.StatusForbidden, "access_revoked", "access no longer valid")
		return
	}
	if !f.hasSession(parsed.sessionHandle, b) {
		forwardWriteJSONError(stats, http.StatusNotFound, "session_not_found", "unknown or expired session")
		return
	}

	target, status, code, msg := f.acquireAndValidate(reqCtx, activeID, b, h)
	if status != 0 {
		_, _ = f.retireSession(parsed.sessionHandle, b)
		forwardWriteJSONError(stats, status, code, msg)
		return
	}

	upstreamID, ok := f.retireSession(parsed.sessionHandle, b)
	if !ok {
		forwardWriteJSONError(stats, http.StatusNotFound, "session_not_found", "unknown or expired session")
		return
	}

	delTimeout := f.timeout
	if delTimeout > forwardDeleteUpstreamTimeout {
		delTimeout = forwardDeleteUpstreamTimeout
	}
	delCtx, delCancel := context.WithTimeout(reqCtx, delTimeout)
	defer delCancel()

	body := newForwardNonReplayBody(nil)
	outReq, err := http.NewRequestWithContext(delCtx, http.MethodDelete, target.Resource, body)
	if err == nil {
		outReq.ContentLength = 0
		outReq.GetBody = nil
		outReq.Trailer = nil
		outReq.Header = parsed.outbound
		outReq.Header.Set("Mcp-Session-Id", upstreamID)
		outReq.Header.Set("Authorization", "Bearer "+target.AccessToken)
		if resp, doErr := f.doUpstream(outReq); doErr == nil {
			if resp.StatusCode == http.StatusUnauthorized && h.Rejected != nil {
				h.Rejected(target)
			}
			_ = resp.Body.Close()
		}
	} else {
		_ = body.Close()
	}

	stats.WriteHeader(http.StatusNoContent)
}

func forwardBindWriteDeadline(rc *http.ResponseController, ctx context.Context) func() {
	var (
		mu   sync.Mutex
		done bool
	)
	if deadline, ok := ctx.Deadline(); ok {
		_ = rc.SetWriteDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		if !done {
			_ = rc.SetWriteDeadline(time.Now())
		}
		mu.Unlock()
	})
	return func() {
		stop()
		mu.Lock()
		done = true
		_ = rc.SetWriteDeadline(time.Time{})
		mu.Unlock()
	}
}

func forwardBindReadDeadline(rc *http.ResponseController, ctx context.Context) func() {
	var (
		mu   sync.Mutex
		done bool
	)
	if deadline, ok := ctx.Deadline(); ok {
		_ = rc.SetReadDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		if !done {
			_ = rc.SetReadDeadline(time.Now())
		}
		mu.Unlock()
	})
	return func() {
		stop()
		mu.Lock()
		done = true
		_ = rc.SetReadDeadline(time.Time{})
		mu.Unlock()
	}
}

func forwardReadBoundedBody(rawW http.ResponseWriter, r *http.Request, ctx context.Context, limit int64) ([]byte, int, string, string) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, 0, "", ""
	}
	rc := http.NewResponseController(rawW)
	releaseRead := forwardBindReadDeadline(rc, ctx)
	defer releaseRead()

	data, err := io.ReadAll(http.MaxBytesReader(rawW, r.Body, limit))
	if err == nil {
		return data, 0, "", ""
	}
	clear(data)
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return nil, http.StatusRequestEntityTooLarge, "body_too_large", "request body too large"
	}
	if ctx.Err() != nil {
		if context.Cause(ctx) == errForwardCanceled {
			return nil, http.StatusServiceUnavailable, "request_canceled", "request canceled"
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, http.StatusRequestTimeout, "request_timeout", "request body timed out"
		}
		return nil, http.StatusServiceUnavailable, "request_canceled", "request canceled"
	}
	return nil, http.StatusBadRequest, "invalid_body", "invalid request body"
}
