package mcpstart

import (
	"fmt"
	"io"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/mcp"
)

// ProxyLoader supplies the run's discovery snapshot on every manager reload.
// Unlike an invocation overlay, discovered connections are never auto-selected.
func ProxyLoader(cfg *config.Config, base ConfigLoader) ConfigLoader {
	if base == nil {
		base = (*mcp.Manager).LoadConfig
	}
	if cfg == nil {
		return base
	}
	servers := cfg.ProxyMCPServers()
	if len(servers) == 0 {
		return base
	}
	return func(manager *mcp.Manager) error {
		manager.SetProxyServers(servers)
		return base(manager)
	}
}

// LoadCatalogue is for standalone list/info/run. Local connections take
// precedence and remain usable when Bridge is offline. Never use this view
// as the basis of a mutation to mcp.json.
func LoadCatalogue(name string, warnings io.Writer) (*mcp.Config, error) {
	local, err := mcp.LoadConfig()
	if err != nil {
		return nil, err
	}
	if _, found := local.Servers[name]; name != "" && found {
		return local, nil
	}
	cfg, err := config.LoadWithoutCredentials()
	if err != nil {
		if name != "" || len(local.Servers) == 0 {
			return nil, fmt.Errorf("load proxy settings: %w", err)
		}
		if warnings != nil {
			fmt.Fprintf(warnings, "warning: listing local MCP servers only: %v\n", err)
		}
		return local, nil
	}
	local.AddProxyServers(cfg.ProxyMCPServers())
	return local, nil
}
