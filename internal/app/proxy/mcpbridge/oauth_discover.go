package mcpbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	mcpoauth "github.com/term-llm/term-llm/internal/mcp/oauth"
)

const (
	authMethodClientSecretBasic = "client_secret_basic"
	authMethodClientSecretPost  = "client_secret_post"

	maxMetadataBodyBytes          = 256 << 10 // 256 KiB
	maxChallengeProbeDiscardBytes = 4 << 10   // 4 KiB
	maxWWWAuthenticateBytes       = 16 << 10  // 16 KiB

	discoveryProbeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"term-llm","version":"1.0.0"}}}`
)

var (
	oauthErrRedirectDisallowed = errors.New("redirects are not allowed")
	oauthErrMetadataNotFound   = errors.New("metadata endpoint not found")
)

var reservedAuthorizationQueryParams = map[string]struct{}{
	"client_id":             {},
	"code_challenge":        {},
	"code_challenge_method": {},
	"redirect_uri":          {},
	"resource":              {},
	"response_type":         {},
	"scope":                 {},
	"state":                 {},
}

// Discover performs unauthenticated OAuth discovery for a remote MCP Streamable
// HTTP endpoint using RFC 9728 protected resource metadata and RFC 8414 / OIDC
// authorization server metadata. It enforces public HTTPS destinations, exact
// resource and issuer matching, PKCE S256 support, and confidential client
// authentication without guessing fallback endpoints or protocols.
func Discover(ctx context.Context, client *http.Client, resource string) (Metadata, error) {
	if ctx == nil {
		return Metadata{}, errors.New("context is required")
	}
	if client == nil {
		return Metadata{}, errors.New("HTTP client is required")
	}
	resourceURL, err := validateResourceURL(resource)
	if err != nil {
		return Metadata{}, err
	}

	safeClient := wrapOAuthHTTPClient(client, "")

	challengeMetaURL, challengeScope, err := probeResourceChallenge(ctx, safeClient, resource)
	if err != nil {
		return Metadata{}, err
	}

	prm, issuerURL, err := discoverProtectedResource(ctx, safeClient, resourceURL, resource, challengeMetaURL)
	if err != nil {
		return Metadata{}, err
	}
	issuer := prm.AuthorizationServers[0]

	asm, err := discoverAuthServer(ctx, safeClient, issuerURL, issuer)
	if err != nil {
		return Metadata{}, err
	}

	authMethod, err := selectTokenAuthMethod(asm.TokenEndpointAuthMethodsSupported)
	if err != nil {
		return Metadata{}, err
	}

	scope, err := selectRequestedScope(challengeScope, prm.ScopesSupported)
	if err != nil {
		return Metadata{}, err
	}

	return Metadata{
		Resource:              resource,
		Issuer:                asm.Issuer,
		AuthorizationEndpoint: asm.AuthorizationEndpoint,
		TokenEndpoint:         asm.TokenEndpoint,
		AuthMethod:            authMethod,
		Scope:                 scope,
		RequireIssuer:         asm.AuthorizationResponseIssParameterSupported,
	}, nil
}

func probeResourceChallenge(ctx context.Context, client *http.Client, resource string) (metadataURL, scope string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, resource, strings.NewReader(discoveryProbeBody))
	if err != nil {
		return "", "", errors.New("invalid MCP endpoint URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", sanitizeOAuthTransportError("MCP endpoint", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxChallengeProbeDiscardBytes))
	_ = resp.Body.Close()

	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return "", "", errors.New("MCP endpoint returned a redirect, which is not allowed")
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", "", errors.New("MCP endpoint is rate limited")
	case resp.StatusCode >= 500:
		return "", "", fmt.Errorf("MCP endpoint returned HTTP %d", resp.StatusCode)
	case resp.StatusCode == http.StatusUnauthorized:
		return extractBearerChallenge(resp.Header.Values("WWW-Authenticate"))
	default:
		return "", "", nil
	}
}

func extractBearerChallenge(headers []string) (metadataURL, scope string, err error) {
	if len(headers) == 0 {
		return "", "", nil
	}
	total := 0
	for _, h := range headers {
		total += len(h)
		if total > maxWWWAuthenticateBytes {
			return "", "", errors.New("MCP endpoint returned an oversized WWW-Authenticate header")
		}
	}
	challenges, parseErr := oauthex.ParseWWWAuthenticate(headers)
	if parseErr != nil {
		return "", "", errors.New("MCP endpoint returned a malformed WWW-Authenticate header")
	}
	for _, ch := range challenges {
		if ch.Scheme != "bearer" {
			continue
		}
		if rawMeta := ch.Params["resource_metadata"]; rawMeta != "" {
			if _, err := validatePublicHTTPSURL(rawMeta, "resource_metadata URL"); err != nil {
				return "", "", err
			}
			if metadataURL != "" && metadataURL != rawMeta {
				return "", "", errors.New("MCP endpoint advertised conflicting resource_metadata URLs")
			}
			metadataURL = rawMeta
		}
		if rawScope := ch.Params["scope"]; rawScope != "" {
			normalized, err := normalizeScopeString(rawScope)
			if err != nil {
				return "", "", fmt.Errorf("MCP endpoint challenge scope: %w", err)
			}
			if scope != "" && scope != normalized {
				return "", "", errors.New("MCP endpoint advertised conflicting challenge scopes")
			}
			scope = normalized
		}
	}
	return metadataURL, scope, nil
}

func discoverProtectedResource(ctx context.Context, client *http.Client, resourceURL *url.URL, resource, challengeMetaURL string) (*oauthex.ProtectedResourceMetadata, *url.URL, error) {
	var prm *oauthex.ProtectedResourceMetadata
	if challengeMetaURL != "" {
		var err error
		prm, err = fetchMetadataJSON[oauthex.ProtectedResourceMetadata](ctx, client, challengeMetaURL, "protected resource metadata")
		if err != nil {
			if errors.Is(err, oauthErrMetadataNotFound) {
				return nil, nil, errors.New("advertised protected resource metadata URL was not found")
			}
			return nil, nil, err
		}
	} else {
		for _, candidate := range protectedResourceWellKnownURLs(resourceURL) {
			resolved, err := fetchMetadataJSON[oauthex.ProtectedResourceMetadata](ctx, client, candidate, "protected resource metadata")
			if err != nil {
				if errors.Is(err, oauthErrMetadataNotFound) {
					continue
				}
				return nil, nil, err
			}
			prm = resolved
			break
		}
		if prm == nil {
			return nil, nil, errors.New("MCP endpoint does not advertise OAuth protected resource metadata (RFC 9728)")
		}
	}

	if prm.Resource != resource {
		return nil, nil, errors.New("protected resource metadata resource does not match MCP endpoint")
	}
	if len(prm.BearerMethodsSupported) > 0 && !slices.Contains(prm.BearerMethodsSupported, "header") {
		return nil, nil, errors.New("protected resource does not support Authorization header bearer tokens")
	}
	if len(prm.AuthorizationServers) == 0 {
		return nil, nil, errors.New("protected resource metadata does not specify an authorization server")
	}
	if len(prm.AuthorizationServers) > 1 {
		return nil, nil, errors.New("protected resource metadata must specify a single authorization server")
	}
	issuerURL, err := validateIssuerURL(prm.AuthorizationServers[0])
	if err != nil {
		return nil, nil, err
	}
	return prm, issuerURL, nil
}

func protectedResourceWellKnownURLs(resourceURL *url.URL) []string {
	pathSuffix := strings.Trim(resourceURL.Path, "/")
	rawSuffix := ""
	if resourceURL.RawPath != "" {
		rawSuffix = strings.Trim(resourceURL.RawPath, "/")
	}
	var urls []string
	if pathSuffix != "" {
		urls = append(urls, joinWellKnownURL(resourceURL, "/.well-known/oauth-protected-resource/", pathSuffix, rawSuffix))
	}
	urls = append(urls, joinWellKnownURL(resourceURL, "/.well-known/oauth-protected-resource", "", ""))
	return urls
}

func discoverAuthServer(ctx context.Context, client *http.Client, issuerURL *url.URL, issuer string) (*oauthex.AuthServerMeta, error) {
	var asm *oauthex.AuthServerMeta
	for _, candidate := range authServerWellKnownURLs(issuerURL) {
		resolved, err := fetchMetadataJSON[oauthex.AuthServerMeta](ctx, client, candidate, "authorization server metadata")
		if err != nil {
			if errors.Is(err, oauthErrMetadataNotFound) {
				continue
			}
			return nil, err
		}
		asm = resolved
		break
	}
	if asm == nil {
		return nil, errors.New("authorization server does not publish OAuth or OpenID Connect metadata")
	}
	if err := validateAuthServerMetadata(asm, issuer); err != nil {
		return nil, err
	}
	return asm, nil
}

func authServerWellKnownURLs(issuerURL *url.URL) []string {
	pathSuffix := strings.Trim(issuerURL.Path, "/")
	rawSuffix := ""
	if issuerURL.RawPath != "" {
		rawSuffix = strings.Trim(issuerURL.RawPath, "/")
	}
	if pathSuffix == "" {
		return []string{
			joinWellKnownURL(issuerURL, "/.well-known/oauth-authorization-server", "", ""),
			joinWellKnownURL(issuerURL, "/.well-known/openid-configuration", "", ""),
		}
	}
	return []string{
		joinWellKnownURL(issuerURL, "/.well-known/oauth-authorization-server/", pathSuffix, rawSuffix),
		joinWellKnownURL(issuerURL, "/.well-known/openid-configuration/", pathSuffix, rawSuffix),
		joinWellKnownAppendURL(issuerURL, pathSuffix, rawSuffix, "/.well-known/openid-configuration"),
	}
}

func validateAuthServerMetadata(asm *oauthex.AuthServerMeta, expectedIssuer string) error {
	if asm.Issuer != expectedIssuer {
		return errors.New("authorization server metadata issuer does not match discovered issuer")
	}
	if _, err := validateAuthorizationEndpointURL(asm.AuthorizationEndpoint); err != nil {
		return err
	}
	if _, err := validatePublicHTTPSURL(asm.TokenEndpoint, "token endpoint"); err != nil {
		return err
	}
	if !slices.Contains(asm.ResponseTypesSupported, "code") {
		return errors.New("authorization server does not support the authorization code response type")
	}
	if len(asm.GrantTypesSupported) > 0 {
		if !slices.Contains(asm.GrantTypesSupported, "authorization_code") {
			return errors.New("authorization server does not support the authorization_code grant type")
		}
		if !slices.Contains(asm.GrantTypesSupported, "refresh_token") {
			return errors.New("authorization server does not support the refresh_token grant type")
		}
	}
	if !slices.Contains(asm.CodeChallengeMethodsSupported, "S256") {
		return errors.New("authorization server does not advertise PKCE S256 support")
	}
	return nil
}

func selectTokenAuthMethod(supported []string) (string, error) {
	if len(supported) == 0 {
		// RFC 8414 Section 2 default when token_endpoint_auth_methods_supported is omitted.
		return authMethodClientSecretBasic, nil
	}
	if slices.Contains(supported, authMethodClientSecretBasic) {
		return authMethodClientSecretBasic, nil
	}
	if slices.Contains(supported, authMethodClientSecretPost) {
		return authMethodClientSecretPost, nil
	}
	return "", errors.New("authorization server does not support confidential client authentication (client_secret_basic or client_secret_post)")
}

func selectRequestedScope(challengeScope string, resourceScopes []string) (string, error) {
	if challengeScope != "" {
		return challengeScope, nil
	}
	if len(resourceScopes) == 0 {
		return "", nil
	}
	return normalizeScopeTokens(resourceScopes)
}

func fetchMetadataJSON[T any](ctx context.Context, client *http.Client, targetURL, label string) (*T, error) {
	if _, err := validatePublicHTTPSURL(targetURL, label+" URL"); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid %s URL", label)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, sanitizeOAuthTransportError(label, err)
	}
	body, readErr := readOAuthBoundedBody(resp.Body, maxMetadataBodyBytes)
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, oauthErrMetadataNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned HTTP %d", label, resp.StatusCode)
	}
	if readErr != nil {
		return nil, fmt.Errorf("%s: %w", label, readErr)
	}
	if !isOAuthJSONContentType(resp.Header.Get("Content-Type")) {
		return nil, fmt.Errorf("%s did not return application/json", label)
	}
	var out T
	if err := decodeOAuthJSONObject(body, &out); err != nil {
		return nil, fmt.Errorf("invalid %s JSON", label)
	}
	return &out, nil
}

func joinWellKnownURL(base *url.URL, prefix, pathSuffix, rawSuffix string) string {
	u := url.URL{
		Scheme: base.Scheme,
		Host:   base.Host,
		Path:   prefix + pathSuffix,
	}
	if rawSuffix != "" {
		u.RawPath = prefix + rawSuffix
	}
	return u.String()
}

func joinWellKnownAppendURL(base *url.URL, pathSuffix, rawSuffix, suffix string) string {
	u := url.URL{
		Scheme: base.Scheme,
		Host:   base.Host,
		Path:   "/" + pathSuffix + suffix,
	}
	if rawSuffix != "" {
		u.RawPath = "/" + rawSuffix + suffix
	}
	return u.String()
}

func validateMetadata(m Metadata) error {
	if _, err := validateResourceURL(m.Resource); err != nil {
		return err
	}
	if _, err := validateIssuerURL(m.Issuer); err != nil {
		return err
	}
	if _, err := validateAuthorizationEndpointURL(m.AuthorizationEndpoint); err != nil {
		return err
	}
	if _, err := validatePublicHTTPSURL(m.TokenEndpoint, "token endpoint"); err != nil {
		return err
	}
	if m.AuthMethod != authMethodClientSecretBasic && m.AuthMethod != authMethodClientSecretPost {
		return errors.New("unsupported token endpoint authentication method")
	}
	if m.Scope != "" {
		if _, err := normalizeScopeString(m.Scope); err != nil {
			return fmt.Errorf("metadata scope: %w", err)
		}
	}
	return nil
}

func validateResourceURL(raw string) (*url.URL, error) {
	u, err := validatePublicHTTPSURL(raw, "MCP resource URL")
	if err != nil {
		return nil, err
	}
	if u.RawQuery != "" || u.ForceQuery {
		return nil, errors.New("MCP resource URL must not include a query string")
	}
	return u, nil
}

func validateIssuerURL(raw string) (*url.URL, error) {
	u, err := validatePublicHTTPSURL(raw, "authorization server issuer")
	if err != nil {
		return nil, err
	}
	if u.RawQuery != "" || u.ForceQuery {
		return nil, errors.New("authorization server issuer must not include a query string")
	}
	return u, nil
}

func validateAuthorizationEndpointURL(raw string) (*url.URL, error) {
	u, err := validatePublicHTTPSURL(raw, "authorization endpoint")
	if err != nil {
		return nil, err
	}
	if u.RawQuery != "" {
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return nil, errors.New("authorization endpoint has malformed query string")
		}
		for key := range query {
			if _, reserved := reservedAuthorizationQueryParams[strings.ToLower(key)]; reserved {
				return nil, errors.New("authorization endpoint must not pre-populate OAuth parameters")
			}
		}
	}
	return u, nil
}

func validatePublicHTTPSURL(raw, label string) (*url.URL, error) {
	if raw == "" {
		return nil, fmt.Errorf("%s is required", label)
	}
	if strings.TrimSpace(raw) != raw || containsControlOrWhitespace(raw) {
		return nil, fmt.Errorf("%s contains invalid characters", label)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || !mcpoauth.PublicHTTPS(u) {
		return nil, fmt.Errorf("%s must be a public HTTPS URL", label)
	}
	return u, nil
}

func validateCallbackURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("callback URL is required")
	}
	if strings.TrimSpace(raw) != raw || containsControlOrWhitespace(raw) {
		return nil, errors.New("callback URL contains invalid characters")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path == "" {
		return nil, errors.New("callback URL must be an HTTPS URL without query or fragment")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errors.New("callback URL has an invalid port")
		}
	}
	hostCheck := *u
	hostCheck.Host = net.JoinHostPort(u.Hostname(), "443")
	if !mcpoauth.PublicHTTPS(&hostCheck) {
		return nil, errors.New("callback URL must use a public HTTPS host")
	}
	return u, nil
}

func containsControlOrWhitespace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func containsControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func normalizeScopeString(raw string) (string, error) {
	if containsControlChars(raw) {
		return "", errors.New("contains control characters")
	}
	return normalizeScopeTokens(strings.Fields(raw))
}

func normalizeScopeTokens(tokens []string) (string, error) {
	seen := make(map[string]struct{}, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, raw := range tokens {
		for _, tok := range strings.Fields(raw) {
			if !validScopeToken(tok) {
				return "", errors.New("contains invalid scope token")
			}
			if _, ok := seen[tok]; ok {
				continue
			}
			seen[tok] = struct{}{}
			out = append(out, tok)
		}
	}
	return strings.Join(out, " "), nil
}

// validScopeToken validates RFC 6749 Section 3.3 scope-token grammar:
// NQCHAR = %x21 / %x23-5B / %x5D-7E.
func validScopeToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b != 0x21 && (b < 0x23 || b > 0x5b) && (b < 0x5d || b > 0x7e) {
			return false
		}
	}
	return true
}

type publicURLTransport struct {
	base        http.RoundTripper
	exactTarget string
}

func (t publicURLTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || !mcpoauth.PublicHTTPS(req.URL) {
		return nil, errors.New("destination must be a public HTTPS URL")
	}
	if t.exactTarget != "" && req.URL.String() != t.exactTarget {
		return nil, errors.New("request destination does not match pinned endpoint")
	}
	return t.base.RoundTrip(req)
}

func wrapOAuthHTTPClient(client *http.Client, exactTarget string) *http.Client {
	base := client.Transport
	if base == nil {
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			base = mcpoauth.LinkedTransport(dt)
		} else {
			base = http.DefaultTransport
		}
	}
	return &http.Client{
		Transport: publicURLTransport{base: base, exactTarget: exactTarget},
		Timeout:   client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return oauthErrRedirectDisallowed
		},
	}
}

func readOAuthBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, errors.New("failed to read response body")
	}
	if int64(len(data)) > limit {
		return nil, errors.New("response body exceeded maximum size")
	}
	return data, nil
}

func isOAuthJSONContentType(header string) bool {
	mediaType, _, err := mime.ParseMediaType(header)
	return err == nil && mediaType == "application/json"
}

// decodeOAuthJSONObject decodes a single JSON object into dst while rejecting
// duplicate top-level keys and trailing non-whitespace bytes.
func decodeOAuthJSONObject(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return errors.New("expected JSON object")
	}
	seen := make(map[string]struct{})
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return errors.New("invalid JSON object key")
		}
		key, ok := keyTok.(string)
		if !ok {
			return errors.New("invalid JSON object key")
		}
		if _, dup := seen[key]; dup {
			return errors.New("duplicate JSON object key")
		}
		seen[key] = struct{}{}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return errors.New("invalid JSON object value")
		}
	}
	if _, err := dec.Token(); err != nil {
		return errors.New("unterminated JSON object")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected trailing JSON data")
	}
	return json.Unmarshal(data, dst)
}

func sanitizeOAuthTransportError(label string, err error) error {
	if errors.Is(err, oauthErrRedirectDisallowed) {
		return fmt.Errorf("%s returned a redirect, which is not allowed", label)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%s request canceled: %w", label, context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s request timed out: %w", label, context.DeadlineExceeded)
	}
	return fmt.Errorf("%s request failed", label)
}
