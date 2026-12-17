package config

import (
	"fmt"
	"maps"
	"strings"

	"github.com/term-llm/term-llm/internal/proxyprofile"
)

// ProxyMCPServer is a runtime-only Bridge MCP endpoint bound by approved proxy
// discovery. The token is already resolved and caller-tagged; neither it nor
// the endpoint is ever persisted or serialized.
type ProxyMCPServer struct {
	URL   string `mapstructure:"-" yaml:"-" json:"-"`
	Token string `mapstructure:"-" yaml:"-" json:"-"`
	Host  string `mapstructure:"-" yaml:"-" json:"-"`
}

// ProxyMCPServers returns a copy of the approved, selected Bridge MCP servers
// keyed by MCP server ID.
func (c *Config) ProxyMCPServers() map[string]ProxyMCPServer {
	if c == nil {
		return nil
	}
	return maps.Clone(c.Proxy.mcpServers)
}

// bindProxyMCPServers records selected, approved MCP servers on the loaded
// configuration. No process-global registry is used: the caller resolves the
// runtime-only endpoint and token from this Config.
func (c *Config) bindProxyMCPServers(root, token string, catalog *proxyDiscoveryCatalog, selected proxySelection, direct map[string]bool) {
	c.Proxy.mcpServers = nil
	for id, m := range catalog.MCPServers {
		if direct[id] || direct["mcp:"+id] || !(selected.all || selected.mcp[id]) {
			continue
		}
		// parseProxyRoot permits plaintext HTTP only on loopback. Preserve
		// the dial address and send the public Host only through that tunnel.
		server := ProxyMCPServer{URL: root + "/mcp/" + id + "/", Token: token}
		if strings.HasPrefix(root, "http://") {
			server.Host = m.Host
		}
		if c.Proxy.mcpServers == nil {
			c.Proxy.mcpServers = make(map[string]ProxyMCPServer)
		}
		c.Proxy.mcpServers[id] = server
	}
}

// validateDiscoveredMCPServers rejects non-canonical server IDs and metadata
// that cannot safely become root+/mcp/<id>/ endpoints.
func validateDiscoveredMCPServers(entries []proxyprofile.MCPDiscoveryServer, providerIDs map[string]bool, routeOwners map[string]string) (map[string]proxyprofile.MCPDiscoveryServer, error) {
	out := make(map[string]proxyprofile.MCPDiscoveryServer, len(entries))
	for _, entry := range entries {
		if !proxyRouteName.MatchString(entry.ID) || out[entry.ID].ID != "" || providerIDs[entry.ID] || routeOwners[entry.ID] != "" {
			return nil, fmt.Errorf("proxy MCP discovery returned invalid or conflicting server id %q", entry.ID)
		}
		if entry.Host != "" && !proxyprofile.ValidPublicAuthority(entry.Host) {
			return nil, fmt.Errorf("proxy MCP discovery server %q returned invalid host metadata", entry.ID)
		}
		out[entry.ID] = entry
	}
	return out, nil
}
