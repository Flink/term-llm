package mcpbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	mcpoauth "github.com/term-llm/term-llm/internal/mcp/oauth"
	"golang.org/x/oauth2"
)

const (
	maxTokenBodyBytes       = 128 << 10       // 128 KiB
	maxTokenLifetimeSeconds = 365 * 24 * 3600 // 1 year
	minPKCEVerifierLen      = 43
	maxPKCEVerifierLen      = 128
)

var (
	errTokenNotSent = errors.New("could not connect to OAuth token endpoint")

	// ErrInvalidClient indicates the authorization server explicitly rejected
	// the OAuth client credentials (error="invalid_client").
	ErrInvalidClient = errors.New("oauth client credentials rejected")

	// ErrInvalidGrant indicates the authorization server explicitly rejected
	// the authorization code or refresh token (error="invalid_grant").
	ErrInvalidGrant = errors.New("oauth authorization grant rejected")
)

// AuthorizationURL constructs the browser authorization URL for a validated
// OAuth metadata record, enforcing public HTTPS endpoints, PKCE S256, and
// RFC 8707 resource binding.
func AuthorizationURL(m Metadata, clientID, callback, state, verifier string) (string, error) {
	if err := validateMetadata(m); err != nil {
		return "", err
	}
	if clientID == "" || containsControlChars(clientID) {
		return "", errors.New("client ID is required")
	}
	if _, err := validateCallbackURL(callback); err != nil {
		return "", err
	}
	if state == "" || containsControlChars(state) {
		return "", errors.New("state is required")
	}
	if err := validatePKCEVerifier(verifier); err != nil {
		return "", err
	}

	u, err := url.Parse(m.AuthorizationEndpoint)
	if err != nil {
		return "", errors.New("invalid authorization endpoint")
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", callback)
	q.Set("state", state)
	q.Set("code_challenge", oauth2.S256ChallengeFromVerifier(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("resource", m.Resource)
	if m.Scope != "" {
		normalizedScope, err := normalizeScopeString(m.Scope)
		if err != nil {
			return "", fmt.Errorf("metadata scope: %w", err)
		}
		if normalizedScope != "" {
			q.Set("scope", normalizedScope)
		}
	}
	u.RawQuery = q.Encode()

	if !mcpoauth.PublicHTTPS(u) {
		return "", errors.New("authorization destination must be a public HTTPS URL")
	}
	return u.String(), nil
}

// Exchange redeems an authorization code at the pinned token endpoint using
// PKCE, RFC 8707 resource binding, and the pinned confidential client
// authentication method. Initial grants without a refresh token or valid
// expiry are rejected.
func Exchange(ctx context.Context, client *http.Client, m Metadata, c Credentials, callback, code, verifier string) (Token, error) {
	if err := validateTokenCallInputs(ctx, client, m, c); err != nil {
		return Token{}, err
	}
	if _, err := validateCallbackURL(callback); err != nil {
		return Token{}, err
	}
	if code == "" || containsControlChars(code) {
		return Token{}, errors.New("authorization code is required")
	}
	if err := validatePKCEVerifier(verifier); err != nil {
		return Token{}, err
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {callback},
		"code_verifier": {verifier},
		"resource":      {m.Resource},
	}

	reply, issuedAt, err := executeTokenRequest(ctx, client, m, c, form)
	if err != nil {
		return Token{}, err
	}
	if reply.RefreshToken == "" {
		return Token{}, errors.New("authorization server did not issue a refresh token")
	}
	if containsControlChars(reply.RefreshToken) {
		return Token{}, errors.New("authorization server returned an invalid refresh token")
	}
	scope, err := parseReportedTokenScope(reply.Scope)
	if err != nil {
		return Token{}, err
	}
	return Token{
		AccessToken:  reply.AccessToken,
		RefreshToken: reply.RefreshToken,
		Scope:        scope,
		Expiry:       issuedAt.Add(time.Duration(reply.expiresIn) * time.Second),
	}, nil
}

// Refresh exchanges a stored refresh token at the pinned token endpoint using
// RFC 8707 resource binding and the pinned confidential client authentication
// method. Unrotated refresh tokens and omitted scopes are preserved from
// previous. Explicit invalid_client and invalid_grant responses wrap
// ErrInvalidClient and ErrInvalidGrant respectively; all other failures are
// ambiguous so the caller can fence appropriately.
func Refresh(ctx context.Context, client *http.Client, m Metadata, c Credentials, previous Token) (Token, error) {
	if err := validateTokenCallInputs(ctx, client, m, c); err != nil {
		return Token{}, err
	}
	if previous.RefreshToken == "" || containsControlChars(previous.RefreshToken) {
		return Token{}, errors.New("refresh token is required")
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {previous.RefreshToken},
		"resource":      {m.Resource},
	}

	reply, issuedAt, err := executeTokenRequest(ctx, client, m, c, form)
	if err != nil {
		return Token{}, err
	}

	refreshToken := previous.RefreshToken
	if reply.RefreshToken != "" {
		if containsControlChars(reply.RefreshToken) {
			return Token{}, errors.New("authorization server returned an invalid refresh token")
		}
		refreshToken = reply.RefreshToken
	}

	scope := previous.Scope
	if strings.TrimSpace(reply.Scope) != "" {
		parsedScope, err := parseReportedTokenScope(reply.Scope)
		if err != nil {
			return Token{}, err
		}
		scope = parsedScope
	}

	return Token{
		AccessToken:  reply.AccessToken,
		RefreshToken: refreshToken,
		Scope:        scope,
		Expiry:       issuedAt.Add(time.Duration(reply.expiresIn) * time.Second),
	}, nil
}

func validateTokenCallInputs(ctx context.Context, client *http.Client, m Metadata, c Credentials) error {
	if ctx == nil {
		return errors.New("context is required")
	}
	if client == nil {
		return errors.New("HTTP client is required")
	}
	if err := validateMetadata(m); err != nil {
		return err
	}
	return validateCredentials(c)
}

func validateCredentials(c Credentials) error {
	if c.ClientID == "" || containsControlChars(c.ClientID) {
		return errors.New("client ID is required")
	}
	if c.ClientSecret == "" || containsControlChars(c.ClientSecret) {
		return errors.New("client secret is required")
	}
	return nil
}

// validatePKCEVerifier checks RFC 7636 Section 4.1 code-verifier syntax:
// 43..128 characters from ALPHA / DIGIT / "-" / "." / "_" / "~".
func validatePKCEVerifier(verifier string) error {
	if len(verifier) < minPKCEVerifierLen || len(verifier) > maxPKCEVerifierLen {
		return errors.New("PKCE code verifier must be between 43 and 128 characters")
	}
	for i := 0; i < len(verifier); i++ {
		b := verifier[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		if !isAlpha && !isDigit && b != '-' && b != '.' && b != '_' && b != '~' {
			return errors.New("PKCE code verifier contains invalid characters")
		}
	}
	return nil
}

type tokenResponse struct {
	AccessToken  string          `json:"access_token"`
	TokenType    string          `json:"token_type"`
	ExpiresIn    json.RawMessage `json:"expires_in"`
	RefreshToken string          `json:"refresh_token"`
	Scope        string          `json:"scope"`
	expiresIn    int64
}

type tokenErrorResponse struct {
	Error string `json:"error"`
}

func executeTokenRequest(ctx context.Context, client *http.Client, m Metadata, c Credentials, form url.Values) (tokenResponse, time.Time, error) {
	if m.AuthMethod == authMethodClientSecretPost {
		form.Set("client_id", c.ClientID)
		form.Set("client_secret", c.ClientSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, time.Time{}, errors.New("invalid token endpoint URL")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if m.AuthMethod == authMethodClientSecretBasic {
		// RFC 6749 Section 2.3.1 requires application/x-www-form-urlencoded
		// encoding of client_id and client_secret before HTTP Basic encoding.
		req.SetBasicAuth(url.QueryEscape(c.ClientID), url.QueryEscape(c.ClientSecret))
	}

	safeClient := wrapOAuthHTTPClient(client, m.TokenEndpoint)
	issuedAt := time.Now().UTC()
	// Only a failed connection acquisition is safe to retry. In particular,
	// cancellation after a write, an HTTP error and a lost response can all
	// mean a rotating refresh token was consumed. An uninstrumented transport
	// also defaults to uncertain, never to retryable.
	var dialing, connected atomic.Bool
	trace := &httptrace.ClientTrace{
		GetConn:      func(string) { dialing.Store(true) },
		GotConn:      func(httptrace.GotConnInfo) { connected.Store(true) },
		WroteRequest: func(httptrace.WroteRequestInfo) { connected.Store(true) },
	}
	resp, err := safeClient.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err != nil {
		if dialing.Load() && !connected.Load() {
			return tokenResponse{}, time.Time{}, errTokenNotSent
		}
		return tokenResponse{}, time.Time{}, sanitizeOAuthTransportError("token endpoint", err)
	}
	body, readErr := readOAuthBoundedBody(resp.Body, maxTokenBodyBytes)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return tokenResponse{}, time.Time{}, classifyTokenEndpointError(resp.StatusCode, body, readErr)
	}
	if readErr != nil {
		return tokenResponse{}, time.Time{}, fmt.Errorf("token response: %w", readErr)
	}
	if !isOAuthJSONContentType(resp.Header.Get("Content-Type")) {
		return tokenResponse{}, time.Time{}, errors.New("token endpoint did not return application/json")
	}

	var reply tokenResponse
	if err := decodeOAuthJSONObject(body, &reply); err != nil {
		return tokenResponse{}, time.Time{}, errors.New("token endpoint returned invalid JSON")
	}
	if err := validateTokenReply(&reply); err != nil {
		return tokenResponse{}, time.Time{}, err
	}
	return reply, issuedAt, nil
}

func validateTokenReply(reply *tokenResponse) error {
	if reply.AccessToken == "" || containsControlOrWhitespace(reply.AccessToken) {
		return errors.New("token response is missing a valid access token")
	}
	if !strings.EqualFold(reply.TokenType, "Bearer") {
		return errors.New("token response returned an unsupported token_type")
	}
	expiresIn, err := parseExpiresIn(reply.ExpiresIn)
	if err != nil {
		return err
	}
	reply.expiresIn = expiresIn
	return nil
}

func parseExpiresIn(raw json.RawMessage) (int64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, errors.New("token response is missing expires_in")
	}
	seconds, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || seconds <= 0 || seconds > maxTokenLifetimeSeconds {
		return 0, errors.New("token response has an invalid expires_in lifetime")
	}
	return seconds, nil
}

func parseReportedTokenScope(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	scope, err := normalizeScopeString(raw)
	if err != nil {
		return "", fmt.Errorf("token response scope: %w", err)
	}
	return scope, nil
}

func classifyTokenEndpointError(status int, body []byte, readErr error) error {
	if (status == http.StatusBadRequest || status == http.StatusUnauthorized) && readErr == nil && len(body) > 0 {
		var errReply tokenErrorResponse
		if decodeOAuthJSONObject(body, &errReply) == nil {
			switch errReply.Error {
			case "invalid_client":
				return fmt.Errorf("token endpoint rejected client credentials: %w", ErrInvalidClient)
			case "invalid_grant":
				return fmt.Errorf("token endpoint rejected grant: %w", ErrInvalidGrant)
			case "invalid_request", "unauthorized_client", "unsupported_grant_type",
				"invalid_scope", "invalid_target", "server_error", "temporarily_unavailable":
				return fmt.Errorf("token endpoint error: %s", errReply.Error)
			}
		}
	}
	return fmt.Errorf("token endpoint returned HTTP %d", status)
}
