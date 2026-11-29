package serve

import (
	"context"
	"net/http"
	"strings"
	"time"

	mcpstart "github.com/term-llm/term-llm/internal/app/runtime/mcpstart"
	"github.com/term-llm/term-llm/internal/app/serve/mcpweb"
	"github.com/term-llm/term-llm/internal/linkeddevices"
	"github.com/term-llm/term-llm/internal/mcp"
	mcpoauth "github.com/term-llm/term-llm/internal/mcp/oauth"
)

func (s *serveServer) handleSessionMCPOAuth(w http.ResponseWriter, r *http.Request, sessionID, serverName, action string) {
	peer, linked := linkeddevices.DeviceFromRequest(r)
	if linked {
		w.Header().Set("Cache-Control", "no-store")
		if peer.MCPInstaller() == "" || action == "logout" {
			writeOpenAIError(w, 403, "permission_error", "MCP account is managed on the host")
			return
		}
	}
	wantMethod := http.MethodPost
	if action == "logout" {
		wantMethod = http.MethodDelete
	}
	if r.Method != wantMethod {
		w.Header().Set("Allow", wantMethod)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed")
		return
	}
	if s.sessionMgr == nil {
		writeOpenAIError(w, http.StatusNotFound, "not_found_error", "session runtime is unavailable")
		return
	}
	rt, err := s.metadataRuntime(r.Context(), sessionID)
	if err != nil || rt == nil {
		status := http.StatusInternalServerError
		if err != nil && strings.Contains(err.Error(), "busy") {
			status = http.StatusConflict
		}
		writeOpenAIError(w, status, "server_error", "session runtime is unavailable")
		return
	}
	if rt.hasActiveRun() || !rt.mu.TryLock() {
		writeOpenAIError(w, http.StatusConflict, "conflict_error", "cannot change MCP authentication while a response is running")
		return
	}
	defer rt.mu.Unlock()
	if rt.hasActiveRun() {
		writeOpenAIError(w, http.StatusConflict, "conflict_error", "cannot change MCP authentication while a response is running")
		return
	}
	if linked {
		if rt.refreshMCPManagerLocked() != nil {
			writeOpenAIError(w, 500, "server_error", "MCP unavailable")
			return
		}
		cfg := rt.mcpManager.Config().Servers[serverName]
		if cfg.LinkedInstaller != peer.DeviceID || rt.mcpManager.CheckAccess(serverName) != nil {
			writeOpenAIError(w, 403, "permission_error", "not an account managed by this device")
			return
		}
		if !mcpweb.PublicCallback(s.cfg.publicURL) {
			writeOpenAIError(w, 409, "conflict_error", "Configure a public HTTPS callback on the host first.")
			return
		}
	}
	if err := rt.ensureMCPManagerLocked(); err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}
	if _, ok := rt.mcpManager.Config().Servers[serverName]; !ok {
		writeOpenAIError(w, http.StatusNotFound, "not_found_error", "MCP server is not configured")
		return
	}

	h := s.mcpHTTP()
	h.SessionOAuth(w, r, sessionID, serverName, action, rt.mcpManager)
}

func (s *serveServer) publishMCPOAuthCompletion(lifetime context.Context, sessionID, serverName, flowID string, manager *mcp.Manager) {
	ctx, cancel := context.WithTimeout(lifetime, 11*time.Minute)
	defer cancel()
	flow, err := mcpoauth.OwnerFlowCoordinator(flowID).Wait(ctx, flowID)
	if err == nil && flow != nil && flow.State == mcpoauth.FlowSucceeded {
		if manager != nil && s.sessionMgr != nil {
			if rt, ok := s.sessionMgr.Get(sessionID); ok {
				rt.mu.Lock()
				selected := containsMCPServer(mcpstart.ParseServerList(rt.mcpSetting), serverName)
				if !selected && s.store != nil {
					if session, getErr := s.store.Get(ctx, sessionID); getErr == nil && session != nil {
						selected = containsMCPServer(mcpstart.ParseServerList(session.MCP), serverName)
					}
				}
				if selected && rt.mcpManager == manager && lifetime.Err() == nil {
					if err := manager.Restart(lifetime, serverName); err == nil {
						delete(rt.mcpAuthRequiredGrants, serverName)
					}
				}
				rt.mu.Unlock()
			}
		}
		s.publishEvent(serveEventInput{Type: serveEventSessionRuntimeChanged, SessionID: sessionID, Reason: "mcp_oauth"})
	}
}

func containsMCPServer(names []string, target string) bool {
	for _, name := range names {
		if name == target {
			return true
		}
	}
	return false
}

func (s *serveServer) mcpOAuthSignedOut(sessionID string) {
	s.publishEvent(serveEventInput{Type: serveEventSessionRuntimeChanged, SessionID: sessionID, Reason: "mcp_oauth"})
}
