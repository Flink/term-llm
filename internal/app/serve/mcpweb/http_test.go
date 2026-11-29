package mcpweb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/mcp"
)

type testWebHost struct{ signedOut string }

func (*testWebHost) PublishMCPOAuthCompletion(context.Context, string, string, string, *mcp.Manager) {
	panic("unexpected OAuth completion")
}
func (h *testWebHost) MCPOAuthSignedOut(sessionID string) { h.signedOut = sessionID }

func TestWebOAuthLogoutPublishesThroughHost(t *testing.T) {
	for _, tc := range []struct {
		name       string
		servers    map[string]mcp.ServerConfig
		wantStatus int
		wantEvent  string
	}{
		{name: "configured", servers: map[string]mcp.ServerConfig{"local": {Command: "not-executed"}}, wantStatus: http.StatusOK, wantEvent: "session"},
		{name: "missing", servers: map[string]mcp.ServerConfig{}, wantStatus: http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := &testWebHost{}
			web := NewWeb(nil, host, WebConfig{})
			manager := mcp.NewManagerWithConfig(&mcp.Config{Servers: tc.servers})
			r := httptest.NewRequest(http.MethodDelete, "/", nil)
			w := httptest.NewRecorder()
			web.SessionOAuth(w, r, "session", "local", "logout", manager)
			if w.Code != tc.wantStatus || host.signedOut != tc.wantEvent {
				t.Fatalf("status = %d, event = %q, body = %s", w.Code, host.signedOut, w.Body.String())
			}
		})
	}
}

func TestWebMutationPolicyPreservesLocalAndAuthenticatedAccess(t *testing.T) {
	for _, tc := range []struct {
		name, remote string
		auth, want   bool
	}{
		{name: "local ipv4", remote: "127.0.0.1:1234", want: true},
		{name: "local ipv6", remote: "[::1]:1234", want: true},
		{name: "authenticated remote", remote: "192.0.2.1:1234", auth: true, want: true},
		{name: "unauthenticated remote", remote: "192.0.2.1:1234"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			web := NewWeb(nil, &testWebHost{}, WebConfig{RequireAuth: tc.auth})
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
			r.RemoteAddr = tc.remote
			w := httptest.NewRecorder()
			if got := web.MutationAllowed(w, r); got != tc.want {
				t.Fatalf("allowed = %v, want %v", got, tc.want)
			}
			if !tc.want && (w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "MCP servers can only be changed on authenticated or local servers")) {
				t.Fatalf("denial = %d %s", w.Code, w.Body.String())
			}
		})
	}
}
