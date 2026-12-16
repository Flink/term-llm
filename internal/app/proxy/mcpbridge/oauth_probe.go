package mcpbridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	mcpoauth "github.com/term-llm/term-llm/internal/mcp/oauth"
)

const (
	maxProbeBodyBytes     = 4 << 20 // 4 MiB for non-SSE responses
	maxProbeEventBytes    = 2 << 20 // 2 MiB per SSE event
	maxProbeTools         = 50
	maxProbeToolPages     = 5
	maxProbeToolNameBytes = 128
	defaultProbeTimeout   = 30 * time.Second
)

var errProbeUnauthorized = errors.New("MCP server rejected access token (HTTP 401)")
var errProbeBodyTooLarge = errors.New("MCP server response exceeded maximum size")

// Probe runs an isolated, bounded MCP protocol check against resource using
// accessToken. It negotiates the protocol version and capabilities via the MCP
// SDK's Streamable HTTP transport (supporting both 2026 and 2025 servers),
// disables standalone GET SSE streams, only requests tools/list when the server
// advertises the tools capability, and never invokes tools/call.
func Probe(ctx context.Context, client *http.Client, resource, accessToken string) (ProbeResult, error) {
	if ctx == nil {
		return ProbeResult{}, errors.New("context is required")
	}
	if client == nil {
		return ProbeResult{}, errors.New("HTTP client is required")
	}
	if _, err := validateResourceURL(resource); err != nil {
		return ProbeResult{}, err
	}
	if accessToken == "" || containsControlOrWhitespace(accessToken) {
		return ProbeResult{}, errors.New("access token is required")
	}

	if _, hasDeadline := ctx.Deadline(); !hasDeadline && client.Timeout == 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultProbeTimeout)
		defer cancel()
	}

	base := client.Transport
	if base == nil {
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			base = mcpoauth.LinkedTransport(dt)
		} else {
			base = http.DefaultTransport
		}
	}
	// Session.Close may use an SDK-owned background context for DELETE.
	// Bound that request independently even with a context-only host client.
	timeout := client.Timeout
	if timeout <= 0 || timeout > defaultProbeTimeout {
		timeout = defaultProbeTimeout
	}
	pt := &probeTransport{
		base:        base,
		resource:    resource,
		accessToken: accessToken,
		maxBody:     maxProbeBodyBytes,
	}
	probeClient := &http.Client{
		Transport: pt,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return oauthErrRedirectDisallowed
		},
	}

	transport := &sdkmcp.StreamableClientTransport{
		Endpoint:             resource,
		HTTPClient:           probeClient,
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
		MaxEventSize:         maxProbeEventBytes,
	}
	mcpClient := sdkmcp.NewClient(&sdkmcp.Implementation{
		Name:    "term-llm-bridge",
		Version: "1.0.0",
	}, nil)

	session, err := mcpClient.Connect(ctx, transport, nil)
	if err != nil {
		return ProbeResult{}, sanitizeProbeError("MCP connection failed", err, pt.lastStatus.Load())
	}
	defer func() { _ = session.Close() }()

	initRes := session.InitializeResult()
	if initRes == nil {
		return ProbeResult{}, errors.New("MCP server did not return initialization metadata")
	}

	result := ProbeResult{
		Protocol:     sanitizeDisplayText(initRes.ProtocolVersion, 64),
		Capabilities: extractCapabilities(initRes.Capabilities),
		Tools:        []string{},
	}

	if initRes.Capabilities != nil && initRes.Capabilities.Tools != nil {
		tools, partial, err := listProbeTools(ctx, session)
		if err != nil {
			return ProbeResult{}, sanitizeProbeError("MCP tools/list failed", err, pt.lastStatus.Load())
		}
		result.Tools = tools
		result.Partial = partial
	}

	return result, nil
}

func extractCapabilities(caps *sdkmcp.ServerCapabilities) []string {
	out := []string{}
	if caps == nil {
		return out
	}
	if caps.Completions != nil {
		out = append(out, "completions")
	}
	if len(caps.Experimental) > 0 {
		out = append(out, "experimental")
	}
	if len(caps.Extensions) > 0 {
		out = append(out, "extensions")
	}
	if caps.Logging != nil {
		out = append(out, "logging")
	}
	if caps.Prompts != nil {
		out = append(out, "prompts")
	}
	if caps.Resources != nil {
		out = append(out, "resources")
	}
	if caps.Tools != nil {
		out = append(out, "tools")
	}
	return out
}

func listProbeTools(ctx context.Context, session *sdkmcp.ClientSession) ([]string, bool, error) {
	tools := []string{}
	seenCursors := make(map[string]struct{})
	cursor := ""

	for page := 0; page < maxProbeToolPages; page++ {
		var params *sdkmcp.ListToolsParams
		if cursor != "" {
			params = &sdkmcp.ListToolsParams{Cursor: cursor}
		}
		res, err := session.ListTools(ctx, params)
		if err != nil {
			return nil, false, err
		}
		if res == nil {
			return tools, false, nil
		}
		for _, tool := range res.Tools {
			if tool == nil {
				continue
			}
			if len(tools) >= maxProbeTools {
				return tools, true, nil
			}
			if name := sanitizeDisplayText(tool.Name, maxProbeToolNameBytes); name != "" {
				tools = append(tools, name)
			}
		}
		if res.NextCursor == "" {
			return tools, false, nil
		}
		if len(tools) >= maxProbeTools || page+1 >= maxProbeToolPages {
			return tools, true, nil
		}
		if _, dup := seenCursors[res.NextCursor]; dup {
			return tools, true, nil
		}
		seenCursors[res.NextCursor] = struct{}{}
		cursor = res.NextCursor
	}
	return tools, true, nil
}

func sanitizeDisplayText(s string, maxBytes int) string {
	cleaned := make([]byte, 0, min(len(s), maxBytes))
	var buf [utf8.UTFMax]byte
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		n := utf8.EncodeRune(buf[:], r)
		if len(cleaned)+n > maxBytes {
			break
		}
		cleaned = append(cleaned, buf[:n]...)
	}
	return string(bytes.TrimSpace(cleaned))
}

type probeTransport struct {
	base        http.RoundTripper
	resource    string
	accessToken string
	maxBody     int64
	lastStatus  atomic.Int32
}

func (t *probeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || !mcpoauth.PublicHTTPS(req.URL) {
		return nil, errors.New("MCP probe destination must be a public HTTPS URL")
	}
	if req.URL.String() != t.resource {
		return nil, errors.New("MCP probe request destination does not match pinned resource")
	}

	cloned := req.Clone(req.Context())
	cloned.Header.Del("Cookie")
	cloned.Header.Set("Authorization", "Bearer "+t.accessToken)

	resp, err := t.base.RoundTrip(cloned)
	if err != nil {
		return nil, err
	}
	t.lastStatus.Store(int32(resp.StatusCode))
	if resp.Body == nil {
		return resp, nil
	}

	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if ct == "text/event-stream" && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}

	data, readErr := io.ReadAll(io.LimitReader(resp.Body, t.maxBody+1))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, errors.New("failed to read MCP response body")
	}
	if int64(len(data)) > t.maxBody {
		return nil, errProbeBodyTooLarge
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return resp, nil
}

func sanitizeProbeError(fallback string, err error, lastStatus int32) error {
	if errors.Is(err, oauthErrRedirectDisallowed) {
		return errors.New("MCP endpoint returned a redirect, which is not allowed")
	}
	if errors.Is(err, errProbeBodyTooLarge) {
		return errProbeBodyTooLarge
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("MCP probe canceled: %w", context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("MCP probe timed out: %w", context.DeadlineExceeded)
	}
	switch lastStatus {
	case http.StatusUnauthorized:
		return errProbeUnauthorized
	case http.StatusForbidden:
		return errors.New("MCP server denied access (HTTP 403)")
	default:
		if lastStatus >= 400 {
			return fmt.Errorf("MCP server returned HTTP %d", lastStatus)
		}
		return errors.New(fallback)
	}
}
