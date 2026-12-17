package mcpweb

import (
	"strings"
	"time"

	mcpstart "github.com/term-llm/term-llm/internal/app/runtime/mcpstart"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/llm/engine"
	"github.com/term-llm/term-llm/internal/mcp"
	mcpoauth "github.com/term-llm/term-llm/internal/mcp/oauth"
)

type ServerView struct {
	Name           string    `json:"name"`
	Configured     bool      `json:"configured"`
	Proxy          bool      `json:"proxy,omitempty"`
	Enabled        bool      `json:"enabled"`
	Status         string    `json:"status"`
	Error          string    `json:"error"`
	RefreshWarning string    `json:"refresh_warning,omitempty"`
	Tools          int       `json:"tools"`
	Active         int       `json:"active,omitempty"`
	Deferred       int       `json:"deferred,omitempty"`
	LoadingMode    string    `json:"loading_mode,omitempty"`
	LastRefresh    time.Time `json:"last_refresh,omitempty"`
	AuthState      string    `json:"auth_state"`
	AuthIssuer     string    `json:"auth_issuer,omitempty"`
	AuthScopes     []string  `json:"auth_scopes,omitempty"`
	AuthExpiresAt  time.Time `json:"auth_expires_at,omitempty"`
	CanSignIn      bool      `json:"can_sign_in"`
	CanSignOut     bool      `json:"can_sign_out"`
}

type DiscoveryView struct {
	ConfiguredMode string `json:"configured_mode"`
	ResolvedMode   string `json:"resolved_mode"`
	Strategy       string `json:"strategy"`
	Reason         string `json:"reason"`
	Pinned         int    `json:"pinned"`
	Active         int    `json:"active"`
	Deferred       int    `json:"deferred"`
	ActiveTokens   int    `json:"active_tokens"`
	DeferredTokens int    `json:"deferred_tokens"`
	DynamicActive  int    `json:"dynamic_active"`
	DynamicLimit   int    `json:"dynamic_limit"`
	EvictionCount  int    `json:"eviction_count"`
}

type SessionResponse struct {
	Servers   []ServerView   `json:"servers"`
	Enabled   []string       `json:"enabled"`
	Discovery *DiscoveryView `json:"tool_discovery,omitempty"`
}

// BuildState projects manager and discovery state without acquiring a runtime.
// The caller retains its existing runtime lock for the full projection.
func BuildState(manager *mcp.Manager, engine *engine.Engine, mcpSetting, sessionID string) SessionResponse {
	resp := SessionResponse{
		Servers: []ServerView{},
		Enabled: []string{},
	}
	if manager == nil {
		return resp
	}

	available := manager.AvailableServers()
	availableSet := stringSet(available)
	configServers := map[string]mcp.ServerConfig{}
	if cfg := manager.Config(); cfg != nil {
		configServers = cfg.Servers
	}
	mcpSetting = strings.Join(manager.FilterSelection(mcpstart.ParseServerList(mcpSetting)), ",")
	enabled := mcpstart.NormalizeSelection(append(manager.EnabledServers(), mcpstart.ParseServerList(mcpSetting)...))
	enabledSet := stringSet(enabled)
	states := make(map[string]mcp.ServerState)
	authStatuses := manager.AuthStatuses()
	for _, state := range manager.GetAllStates() {
		states[state.Name] = state
	}
	toolCounts := make(map[string]int)
	for _, tool := range manager.AllTools() {
		server := mcpServerNameFromToolName(tool.Name)
		if server != "" {
			toolCounts[server]++
		}
	}
	var discovery *core.ToolDiscoveryDiagnostics
	discoveryServers := make(map[string]core.ToolDiscoveryServerDiagnostic)
	if engine != nil {
		if diagnostics, ok := engine.ToolDiscoveryDiagnostics(sessionID); ok {
			discovery = &diagnostics
			for _, server := range diagnostics.Servers {
				discoveryServers[server.Name] = server
			}
		}
	}

	resp.Enabled = append(resp.Enabled, enabled...)
	for _, name := range available {
		status, err := manager.ServerStatus(name)
		view := ServerView{
			Name:       name,
			Configured: true,
			Proxy:      configServers[name].IsProxy(),
			Enabled:    enabledSet[name],
			Status:     string(status),
			Tools:      toolCounts[name],
		}
		if err != nil {
			view.Error = err.Error()
		}
		if authStatus, ok := authStatuses[name]; ok {
			view.AuthState = string(authStatus.State)
			view.AuthIssuer = authStatus.Issuer
			view.AuthScopes = append([]string(nil), authStatus.Scopes...)
			view.AuthExpiresAt = authStatus.ExpiresAt
			view.CanSignIn = authStatus.CanSignIn
			view.CanSignOut = authStatus.CanSignOut
		} else {
			view.AuthState = string(mcpoauth.AuthNotNeeded)
		}
		if state, ok := states[name]; ok {
			view.LastRefresh = state.LastToolRefresh
			if state.RefreshError != nil {
				view.RefreshWarning = state.RefreshError.Error()
			}
		}
		if server, ok := discoveryServers[name]; ok {
			view.Active = server.Pinned + server.Active
			view.Deferred = server.Deferred
			view.LoadingMode = server.ResolvedMode
		}
		resp.Servers = append(resp.Servers, view)
	}
	for _, name := range mcpstart.ParseServerList(mcpSetting) {
		if availableSet[name] {
			continue
		}
		resp.Servers = append(resp.Servers, ServerView{
			Name:       name,
			Configured: false,
			Enabled:    true,
			Status:     string(mcp.StatusFailed),
			Error:      "MCP server is not configured",
		})
	}
	if discovery != nil {
		resp.Discovery = &DiscoveryView{
			ConfiguredMode: discovery.ConfiguredMode,
			ResolvedMode:   discovery.ResolvedMode,
			Strategy:       discovery.Strategy,
			Reason:         discovery.Reason,
			Pinned:         discovery.PinnedCount,
			Active:         discovery.ActiveMCPCount,
			Deferred:       discovery.DeferredCount,
			ActiveTokens:   discovery.PinnedTokens + discovery.ActiveMCPTokens,
			DeferredTokens: discovery.DeferredTokens,
			DynamicActive:  discovery.DynamicActive,
			DynamicLimit:   discovery.DynamicLimit,
			EvictionCount:  discovery.EvictionCount,
		}
	}
	return resp
}

func stringSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		if value != "" {
			set[value] = true
		}
	}
	return set
}
func mcpServerNameFromToolName(name string) string {
	server, _, ok := strings.Cut(name, "__")
	if !ok {
		return ""
	}
	return server
}
