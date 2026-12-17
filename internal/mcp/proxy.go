package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/term-llm/term-llm/internal/config"
)

const maxMCPServerNameLen = 64

// proxyBinding holds the runtime-only proxy identity and credential. Keeping
// it behind a private pointer means it is never serialized or printed.
type proxyBinding struct {
	source   string
	endpoint string
	token    string
	host     string
}

// IsProxy reports whether this server is a runtime-only definition supplied by
// the local proxy. Proxy servers never use OAuth or sampling and are excluded
// from persisted configuration.
func (s ServerConfig) IsProxy() bool {
	return s.proxy != nil
}

// AddProxyServers merges runtime-only proxy server definitions into the
// configuration. Existing entries always take priority. Each valid proxy ID is
// used directly as its natural server name; collisions and invalid/oversized
// IDs fall back deterministically to proxy-<id>, reserving every other valid
// proxy ID so a fallback can never steal another proxy's natural name.
func (c *Config) AddProxyServers(servers map[string]config.ProxyMCPServer) {
	if c == nil || len(servers) == 0 {
		return
	}
	if c.Servers == nil {
		c.Servers = make(map[string]ServerConfig)
	}
	ids := slices.Sorted(maps.Keys(servers))
	natural := make(map[string]bool, len(ids))
	for _, id := range ids {
		if ValidateServerName(id) == nil {
			natural[id] = true
		}
	}
	occupied := make(map[string]bool, len(c.Servers)+len(ids))
	for name := range c.Servers {
		occupied[name] = true
	}
	for _, id := range ids {
		name := id
		if ValidateServerName(name) != nil || occupied[name] {
			name = proxyFallbackName(id, natural, occupied)
		}
		occupied[name] = true
		def := servers[id]
		c.Servers[name] = ServerConfig{
			Type:  "http",
			URL:   def.URL,
			proxy: &proxyBinding{source: id, endpoint: def.URL, token: def.Token, host: def.Host},
		}
	}
}

func proxyFallbackName(id string, natural, occupied map[string]bool) string {
	base := cleanServerName("proxy-" + id)
	for n := 1; ; n++ {
		candidate := base
		if n > 1 {
			suffix := fmt.Sprintf("-%d", n)
			prefix := base
			if len(prefix)+len(suffix) > maxMCPServerNameLen {
				prefix = strings.TrimRight(prefix[:maxMCPServerNameLen-len(suffix)], "-._")
			}
			candidate = prefix + suffix
		}
		if occupied[candidate] || natural[candidate] {
			continue
		}
		if ValidateServerName(candidate) == nil {
			return candidate
		}
	}
}

// MarshalJSON omits runtime-only proxy servers so loading and saving mcp.json
// can never persist proxy definitions or credentials.
func (c Config) MarshalJSON() ([]byte, error) {
	type persistedConfig Config
	servers := maps.Clone(c.Servers)
	for name, server := range servers {
		if server.IsProxy() {
			delete(servers, name)
		}
	}
	c.Servers = servers
	return json.Marshal(persistedConfig(c))
}

func proxyTokenDigest(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SetProxyServers stores runtime-only proxy server definitions for subsequent
// Manager.LoadConfig calls. Definitions are copied and never written to mcp.json.
func (m *Manager) SetProxyServers(servers map[string]config.ProxyMCPServer) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.proxyServers = maps.Clone(servers)
	m.mu.Unlock()
}

func (m *Manager) proxyServersSnapshot() map[string]config.ProxyMCPServer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return maps.Clone(m.proxyServers)
}

// proxyPolicyNames returns every configured-server name whose MCP policy must
// allow this entry. A collision fallback alias cannot escape a denial written
// for the proxy's original ID.
func (s ServerConfig) proxyPolicyNames(alias string) []string {
	if s.proxy == nil || s.proxy.source == "" || s.proxy.source == alias {
		return []string{alias}
	}
	return []string{alias, s.proxy.source}
}
