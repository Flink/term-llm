package serve

import (
	"context"

	"github.com/term-llm/term-llm/internal/app/serve/mcpweb"
	"github.com/term-llm/term-llm/internal/mcp"
)

// serveMCPWeb owns web configuration state, separate from runtime MCP hosting.
type serveMCPWeb struct{ mcpRegistry mcpweb.RegistrySearcher }

type mcpHTTPHostAdapter struct{ server *serveServer }

func (h mcpHTTPHostAdapter) PublishMCPOAuthCompletion(ctx context.Context, sessionID, serverName, flowID string, manager *mcp.Manager) {
	h.server.publishMCPOAuthCompletion(ctx, sessionID, serverName, flowID, manager)
}
func (h mcpHTTPHostAdapter) MCPOAuthSignedOut(sessionID string) {
	h.server.mcpOAuthSignedOut(sessionID)
}

func (s *serveServer) mcpHTTP() *mcpweb.Web {
	return mcpweb.NewWeb(s.mcpRegistry, mcpHTTPHostAdapter{server: s}, mcpweb.WebConfig{PublicURL: s.cfg.publicURL, BasePath: s.cfg.basePath, RequireAuth: s.cfg.requireAuth, ProxyServers: s.cfgRef.ProxyMCPServers})
}
