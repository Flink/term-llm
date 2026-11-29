package server

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
)

// Token sources identify the credential origin reported by serve and Hub startup.
const (
	TokenSourceNone      = ""
	TokenSourceFlag      = "flag"
	TokenSourceEnv       = "env"
	TokenSourceGenerated = "generated"
)

// GenerateToken creates the server's 32-byte URL-safe bearer credential.
func GenerateToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// ResolveToken returns the bearer token to use for the serve command.
// Precedence: --token flag > TERM_LLM_SERVE_TOKEN env > auto-generated.
// When requireAuth is false, returns an empty token and TokenSourceNone.
func ResolveToken(flagValue, envValue string, requireAuth bool, generate func() (string, error)) (string, string, error) {
	if !requireAuth {
		return "", TokenSourceNone, nil
	}
	if t := strings.TrimSpace(flagValue); t != "" {
		return t, TokenSourceFlag, nil
	}
	if t := strings.TrimSpace(envValue); t != "" {
		return t, TokenSourceEnv, nil
	}
	t, err := generate()
	if err != nil {
		return "", TokenSourceNone, fmt.Errorf("generate auth token: %w", err)
	}
	return t, TokenSourceGenerated, nil
}

// AuthSummary describes bearer authentication for startup output.
func AuthSummary(required bool) string {
	if required {
		return "bearer required"
	}
	return "disabled"
}
