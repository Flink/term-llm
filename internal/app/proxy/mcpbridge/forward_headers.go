package mcpbridge

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/term-llm/term-llm/internal/proxyprofile"
	"golang.org/x/net/http/httpguts"
)

const (
	forwardMaxBodyBytes            int64 = 8 << 20
	forwardMaxParamCount                 = 32
	forwardMaxParamTotalBytes            = 8 << 10
	forwardMaxAcceptBytes                = 1 << 10
	forwardMaxContentTypeBytes           = 256
	forwardMaxProtocolVersionBytes       = 128
	forwardMaxMetaValueBytes             = 256
	forwardMaxSessionIDBytes             = 512
	forwardMaxRetryAfterBytes            = 64
	forwardMaxErrorResponseBytes   int64 = 1 << 20
)

type forwardParsedHeaders struct {
	outbound         http.Header
	sessionHandle    string
	hasSessionHandle bool
}

// forwardBuildOutboundHeaders rebuilds the outbound header map strictly from
// the MCP Streamable HTTP allowlist. Caller auth, cookies, identity,
// Last-Event-ID and trailers are never copied.
func forwardBuildOutboundHeaders(in http.Header, isPOST bool) (forwardParsedHeaders, int, string, string) {
	out := make(http.Header)
	out.Set("Accept-Encoding", "identity")

	var (
		sessionVals     []string
		versionVals     []string
		contentTypeVals []string
		methodVals      []string
		nameVals        []string
		acceptBytes     int
		paramCount      int
		paramBytes      int
	)

	for rawKey, values := range in {
		lower := strings.ToLower(rawKey)
		switch {
		case lower == "mcp-session-id":
			sessionVals = append(sessionVals, values...)
		case lower == "mcp-protocol-version":
			versionVals = append(versionVals, values...)
		case lower == "accept":
			for _, v := range values {
				if !httpguts.ValidHeaderFieldValue(v) {
					return forwardParsedHeaders{}, http.StatusBadRequest, "invalid_header", "invalid Accept header"
				}
				acceptBytes += len(v)
				if acceptBytes > forwardMaxAcceptBytes {
					return forwardParsedHeaders{}, http.StatusRequestHeaderFieldsTooLarge, "header_too_large", "Accept header too large"
				}
				out.Add("Accept", v)
			}
		case isPOST && lower == "content-type":
			contentTypeVals = append(contentTypeVals, values...)
		case isPOST && lower == "mcp-method":
			methodVals = append(methodVals, values...)
		case isPOST && lower == "mcp-name":
			nameVals = append(nameVals, values...)
		case isPOST && strings.HasPrefix(lower, "mcp-param-"):
			if len(lower) <= len("mcp-param-") || !httpguts.ValidHeaderFieldName(rawKey) || proxyprofile.ForbiddenUpstreamHeader(rawKey) {
				return forwardParsedHeaders{}, http.StatusBadRequest, "invalid_header", "invalid MCP parameter header"
			}
			canonical := http.CanonicalHeaderKey(rawKey)
			for _, v := range values {
				if !httpguts.ValidHeaderFieldValue(v) {
					return forwardParsedHeaders{}, http.StatusBadRequest, "invalid_header", "invalid MCP parameter header value"
				}
				paramCount++
				paramBytes += len(canonical) + len(v)
				if paramCount > forwardMaxParamCount || paramBytes > forwardMaxParamTotalBytes {
					return forwardParsedHeaders{}, http.StatusRequestHeaderFieldsTooLarge, "mcp_params_too_large", "MCP parameter headers exceed limit"
				}
				out.Add(canonical, v)
			}
		}
	}

	if status, code, msg := forwardSetSingleHeader(out, "Mcp-Protocol-Version", versionVals, forwardMaxProtocolVersionBytes); status != 0 {
		return forwardParsedHeaders{}, status, code, msg
	}
	if isPOST {
		if status, code, msg := forwardSetSingleHeader(out, "Content-Type", contentTypeVals, forwardMaxContentTypeBytes); status != 0 {
			return forwardParsedHeaders{}, status, code, msg
		}
		if status, code, msg := forwardSetSingleHeader(out, "Mcp-Method", methodVals, forwardMaxMetaValueBytes); status != 0 {
			return forwardParsedHeaders{}, status, code, msg
		}
		if status, code, msg := forwardSetSingleHeader(out, "Mcp-Name", nameVals, forwardMaxMetaValueBytes); status != 0 {
			return forwardParsedHeaders{}, status, code, msg
		}
	}

	res := forwardParsedHeaders{outbound: out}
	if len(sessionVals) > 1 {
		return forwardParsedHeaders{}, http.StatusBadRequest, "duplicate_session_header", "duplicate Mcp-Session-Id header"
	}
	if len(sessionVals) == 1 {
		v := sessionVals[0]
		if v == "" || !httpguts.ValidHeaderFieldValue(v) {
			return forwardParsedHeaders{}, http.StatusBadRequest, "invalid_session_header", "invalid Mcp-Session-Id header"
		}
		res.sessionHandle = v
		res.hasSessionHandle = true
	}
	return res, 0, "", ""
}

func forwardSetSingleHeader(dst http.Header, name string, values []string, maxLen int) (int, string, string) {
	if len(values) == 0 {
		return 0, "", ""
	}
	if len(values) > 1 {
		return http.StatusBadRequest, "duplicate_header", "duplicate " + name + " header"
	}
	v := values[0]
	if !httpguts.ValidHeaderFieldValue(v) {
		return http.StatusBadRequest, "invalid_header", "invalid " + name + " header"
	}
	if len(v) > maxLen {
		return http.StatusRequestHeaderFieldsTooLarge, "header_too_large", name + " header too large"
	}
	dst.Set(name, v)
	return 0, "", ""
}

// forwardValidSessionID checks that an MCP session ID is non-empty, bounded,
// and consists solely of visible ASCII characters (0x21..0x7E).
func forwardValidSessionID(s string) bool {
	if s == "" || len(s) > forwardMaxSessionIDBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

func forwardParseTargetResource(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, false
	}
	return u, true
}

func forwardCanonicalResource(raw string) string {
	u, ok := forwardParseTargetResource(raw)
	if !ok {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" && port != "443" {
		host += ":" + port
	}
	path := u.EscapedPath()
	if u.RawQuery != "" {
		return "https://" + host + path + "?" + u.RawQuery
	}
	return "https://" + host + path
}

func forwardSanitizeContentType(raw string, status int, token string) (mediaType, normalized string, safe bool) {
	mt, params, err := mime.ParseMediaType(raw)
	if err != nil {
		return "", "", false
	}
	mediaType = strings.ToLower(mt)
	switch {
	case status >= 200 && status < 300:
		if mediaType != "application/json" && mediaType != "text/event-stream" {
			return "", "", false
		}
	case status >= 400:
		if mediaType != "application/json" && mediaType != "text/plain" {
			return "", "", false
		}
	default:
		return "", "", false
	}
	charset := strings.TrimSpace(params["charset"])
	if charset != "" && forwardValidCharsetToken(charset) && !forwardContainsToken(charset, token) {
		return mediaType, mediaType + "; charset=" + charset, true
	}
	return mediaType, mediaType, true
}

func forwardValidCharsetToken(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}

func forwardContainsToken(value, token string) bool {
	if token == "" || value == "" {
		return false
	}
	if strings.Contains(value, token) {
		return true
	}
	if escaped := url.PathEscape(token); escaped != token && strings.Contains(value, escaped) {
		return true
	}
	if escaped := url.QueryEscape(token); escaped != token && strings.Contains(value, escaped) {
		return true
	}
	return false
}

func forwardSafeResponseHeader(values []string, maxLen int, token string) (string, bool) {
	if len(values) != 1 {
		return "", false
	}
	v := strings.TrimSpace(values[0])
	if v == "" || len(v) > maxLen || !httpguts.ValidHeaderFieldValue(v) || forwardContainsToken(v, token) {
		return "", false
	}
	return v, true
}

// forwardHasInsufficientScope reports whether any WWW-Authenticate header
// contains an RFC 6750 Bearer challenge with error="insufficient_scope".
func forwardHasInsufficientScope(values []string) bool {
	for _, raw := range values {
		if forwardHeaderHasInsufficientScope(raw) {
			return true
		}
	}
	return false
}

func forwardHeaderHasInsufficientScope(s string) bool {
	i := 0
	n := len(s)
	inBearer := false

	skipWS := func() {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == ',') {
			i++
		}
	}
	readToken := func() string {
		start := i
		for i < n && forwardIsHTTPTokenChar(s[i]) {
			i++
		}
		return s[start:i]
	}
	readValue := func() string {
		if i < n && s[i] == '"' {
			i++
			var b strings.Builder
			for i < n {
				c := s[i]
				i++
				if c == '\\' && i < n {
					b.WriteByte(s[i])
					i++
					continue
				}
				if c == '"' {
					break
				}
				b.WriteByte(c)
			}
			return b.String()
		}
		start := i
		for i < n && s[i] != ',' && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		return s[start:i]
	}

	for i < n {
		skipWS()
		if i >= n {
			break
		}
		tok := readToken()
		if tok == "" {
			i++
			continue
		}
		j := i
		for j < n && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j < n && s[j] == '=' {
			i = j + 1
			for i < n && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			val := readValue()
			if inBearer && strings.EqualFold(tok, "error") && strings.EqualFold(val, "insufficient_scope") {
				return true
			}
			continue
		}
		inBearer = strings.EqualFold(tok, "Bearer")
	}
	return false
}

func forwardIsHTTPTokenChar(c byte) bool {
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}

func forwardWriteJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "{\"error\":%s,\"message\":%s}\n", strconv.Quote(code), strconv.Quote(message))
}

// forwardNonReplayBody wraps a bounded payload in an io.ReadCloser that is
// never nil or http.NoBody (preventing net/http Transport replays) and zeroes
// the buffer on Close.
type forwardNonReplayBody struct {
	mu   sync.Mutex
	buf  []byte
	r    *bytes.Reader
	done bool
}

func newForwardNonReplayBody(payload []byte) *forwardNonReplayBody {
	return &forwardNonReplayBody{buf: payload, r: bytes.NewReader(payload)}
}

func (b *forwardNonReplayBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return 0, io.EOF
	}
	return b.r.Read(p)
}

func (b *forwardNonReplayBody) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.done {
		b.done = true
		clear(b.buf)
		b.buf = nil
	}
	return nil
}
