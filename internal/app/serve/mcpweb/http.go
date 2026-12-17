package mcpweb

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/linkeddevices"
	"github.com/term-llm/term-llm/internal/mcp"
	mcpoauth "github.com/term-llm/term-llm/internal/mcp/oauth"
	"github.com/term-llm/term-llm/internal/terminaltext"
)

// Host keeps OAuth completion runtime lookup and event publishing in the kernel.
type Host interface {
	PublishMCPOAuthCompletion(context.Context, string, string, string, *mcp.Manager)
	MCPOAuthSignedOut(string)
}

type WebConfig struct {
	PublicURL, BasePath string
	RequireAuth         bool
	ProxyServers        func() map[string]config.ProxyMCPServer
}

type Web struct {
	Handler
	host Host
	cfg  WebConfig
}

// NewWeb binds configuration management and OAuth HTTP handlers to a host.
func NewWeb(registry RegistrySearcher, host Host, cfg WebConfig) *Web {
	h := &Web{host: host, cfg: cfg}
	h.Handler = Handler{Registry: registry, ProxyServers: cfg.ProxyServers, MutationAllowed: h.MutationAllowed}
	return h
}

func (s *Web) MutationAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !s.cfg.RequireAuth && !wire.IsLoopbackRemoteAddr(r.RemoteAddr) {
		wire.WriteOpenAIError(w, http.StatusForbidden, "permission_error", "MCP servers can only be changed on authenticated or local servers")
		return false
	}
	return true
}

type serveMCPOAuthStartRequest struct {
	Force bool `json:"force"`
}

type serveMCPOAuthCancelRequest struct {
	FlowID string `json:"flow_id"`
}

// SessionOAuth runs while the caller holds the runtime lock. The caller also
// validates the runtime and linked-device access before entering this method.
func (s *Web) SessionOAuth(w http.ResponseWriter, r *http.Request, sessionID, serverName, action string, manager *mcp.Manager) {
	peer, linked := linkeddevices.DeviceFromRequest(r)
	switch action {
	case "start":
		var req serveMCPOAuthStartRequest
		if r.Body != nil && r.ContentLength != 0 {
			if err := wire.DecodeJSONBody(r, &req); err != nil {
				wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
				return
			}
		}
		redirectURL, err := s.OAuthCallbackURL(r)
		if err != nil {
			wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		startCtx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		flow, err := manager.StartOAuth(startCtx, serverName, mcp.OAuthStartOptions{
			GrantLifetime: peer.MCPGrantLifetime, RedirectURL: redirectURL, Force: req.Force, SkipReconnect: true,
		})
		if err != nil {
			if linked {
				wire.WriteOpenAIError(w, 502, "oauth_error", "account connection failed")
				return
			}
			wire.WriteOpenAIError(w, http.StatusBadGateway, "oauth_error", safeServeOAuthError(err))
			return
		}
		lifetime := context.Background()
		if linked {
			lifetime = peer.MCPGrantLifetime
		}
		go s.host.PublishMCPOAuthCompletion(lifetime, sessionID, serverName, flow.ID, manager)
		if linked {
			WriteFlow(w, 202, flow)
			return
		}
		wire.WriteJSON(w, http.StatusAccepted, flow)
	case "cancel":
		var req serveMCPOAuthCancelRequest
		if err := wire.DecodeJSONBody(r, &req); err != nil {
			wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		if req.FlowID == "" {
			wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "flow_id is required")
			return
		}
		if err := manager.CancelOAuth(serverName, req.FlowID); err != nil {
			wire.WriteOpenAIError(w, http.StatusConflict, "oauth_error", safeServeOAuthError(err))
			return
		}
		wire.WriteJSON(w, http.StatusOK, map[string]bool{"canceled": true})
	case "logout":
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := manager.LogoutOAuth(ctx, serverName, false); err != nil {
			wire.WriteOpenAIError(w, http.StatusBadGateway, "oauth_error", safeServeOAuthError(err))
			return
		}
		s.host.MCPOAuthSignedOut(sessionID)
		wire.WriteJSON(w, http.StatusOK, map[string]bool{"signed_out": true})
	}
}

func (s *Web) OAuthFlow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		wire.WriteOpenAIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/mcp/oauth/flows/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	if peer, linked := linkeddevices.DeviceFromRequest(r); linked {
		w.Header().Set("Cache-Control", "no-store")
		if peer.MCPInstaller() == "" {
			wire.WriteOpenAIError(w, 403, "permission_error", "not permitted")
			return
		}
		flow, ok := mcpoauth.ForInstaller(peer.DeviceID).Flow(id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		WriteFlow(w, 200, flow)
		return
	}
	flow, ok := mcpoauth.OwnerFlowCoordinator(id).Flow(id)
	if !ok {
		wire.WriteOpenAIError(w, http.StatusNotFound, "not_found_error", "OAuth flow was not found")
		return
	}
	wire.WriteJSON(w, http.StatusOK, flow)
}

func (s *Web) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	query, err := ParseOAuthCallbackQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "This authorization callback is invalid, expired, or was already used.", http.StatusBadRequest)
		return
	}
	flowID, accepted := mcpoauth.CompletePublicCallback(query.Get("state"), query.Get("code"), query.Get("iss"), query.Get("error"))
	if !accepted {
		http.Error(w, "This authorization callback is invalid, expired, or was already used.", http.StatusBadRequest)
		return
	}
	ok := query.Get("code") != ""
	flowJSON, _ := json.Marshal(flowID)
	okJSON, _ := json.Marshal(ok)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'")
	heading := "Connected"
	detail := "You can close this window."
	if !ok {
		heading, detail = "Authorization not completed", "Return to term-llm and try again."
	}
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>%s</title><style>body{font:16px system-ui;margin:3rem;max-width:38rem}h1{font-size:1.5rem}</style><h1>%s</h1><p>%s</p><script>if(window.opener){window.opener.postMessage({type:"term-llm-mcp-oauth",flow_id:%s,ok:%s},window.location.origin)}</script>`, html.EscapeString(heading), html.EscapeString(heading), html.EscapeString(detail), flowJSON, okJSON)
}

func (s *Web) OAuthCallbackURL(r *http.Request) (string, error) {
	if s.cfg.PublicURL != "" {
		return strings.TrimRight(s.cfg.PublicURL, "/") + OAuthCallbackPath, nil
	}
	if r.Host == "" {
		return "", fmt.Errorf("request host is missing; configure serve --public-url")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + s.cfg.BasePath + OAuthCallbackPath, nil
}

func safeServeOAuthError(err error) string {
	if err == nil {
		return ""
	}
	text := terminaltext.SanitizeSingleLine(err.Error())
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return text
}

func ParseSessionOAuthSuffix(suffix string) (server, action string, ok bool) {
	parts := strings.Split(suffix, "/")
	if len(parts) < 3 || parts[0] != "mcp" || parts[1] == "" || parts[2] != "oauth" {
		return "", "", false
	}
	decoded, err := url.PathUnescape(parts[1])
	if err != nil || decoded == "" || strings.Contains(decoded, "/") {
		return "", "", false
	}
	if len(parts) == 3 {
		return decoded, "logout", true
	}
	if len(parts) == 4 && (parts[3] == "start" || parts[3] == "cancel") {
		return decoded, parts[3], true
	}
	return "", "", false
}
