package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/term-llm/term-llm/internal/config"
)

// OverlaySource records where an overlay server definition came from.
type OverlaySource struct {
	Path   string
	Inline bool
}

// ConfigOverlay holds per-invocation server definitions parsed from
// --mcp-config and --strict-mcp-config flags.
type ConfigOverlay struct {
	Servers map[string]ServerConfig
	Strict  bool
	sources map[string]OverlaySource
}

// overlayServer is the dedicated decode target for --mcp-config entries so
// internal fields like linked_devices / linked_installer are never accepted.
type overlayServer struct {
	Type       string            `json:"type,omitempty"`
	Command    string            `json:"command,omitempty"`
	Args       []string          `json:"args,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	URL        string            `json:"url,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	OAuth      *OAuthConfig      `json:"oauth,omitempty"`
	AlwaysLoad []string          `json:"always_load,omitempty"`
	Sampling   *SamplingConfig   `json:"sampling,omitempty"`
}

// ParseConfigOverlay parses repeatable --mcp-config values (file paths or
// inline JSON documents) and --strict-mcp-config into a validated ConfigOverlay.
// It returns (nil, nil) when values is empty and strict is false.
func ParseConfigOverlay(values []string, strict bool) (*ConfigOverlay, error) {
	if len(values) == 0 && !strict {
		return nil, nil
	}
	overlay := &ConfigOverlay{
		Servers: make(map[string]ServerConfig),
		Strict:  strict,
		sources: make(map[string]OverlaySource),
	}
	for i, raw := range values {
		if err := parseOverlayDocument(overlay, i+1, raw); err != nil {
			return nil, err
		}
	}
	return overlay, nil
}

func parseOverlayDocument(overlay *ConfigOverlay, index int, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("--mcp-config #%d: empty value", index)
	}

	var data []byte
	var label string
	var src OverlaySource
	if strings.HasPrefix(trimmed, "{") {
		label = fmt.Sprintf("--mcp-config #%d (inline)", index)
		data = []byte(trimmed)
		src = OverlaySource{Inline: true}
	} else {
		label = fmt.Sprintf("--mcp-config #%d (%s)", index, trimmed)
		var err error
		data, err = os.ReadFile(trimmed)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		src = OverlaySource{Path: trimmed}
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", label, err)
	}
	if top == nil {
		return fmt.Errorf("%s: must be a JSON object", label)
	}

	rawMCPServers, hasMCPServers := top["mcpServers"]
	rawServers, hasServers := top["servers"]
	if hasMCPServers && hasServers {
		return fmt.Errorf("%s: cannot specify both \"mcpServers\" and \"servers\"", label)
	}
	if !hasMCPServers && !hasServers {
		return fmt.Errorf("%s: must contain top-level \"mcpServers\" or \"servers\" object", label)
	}

	keyName := "mcpServers"
	rawEntries := rawMCPServers
	if hasServers {
		keyName = "servers"
		rawEntries = rawServers
	}

	var entries map[string]json.RawMessage
	if err := json.Unmarshal(rawEntries, &entries); err != nil || entries == nil {
		return fmt.Errorf("%s: %q must be a JSON object", label, keyName)
	}

	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		serverCfg, err := decodeOverlayServer(name, entries[name])
		if err != nil {
			return fmt.Errorf("%s: server %q: %w", label, name, err)
		}
		overlay.Servers[name] = serverCfg
		overlay.sources[name] = src
	}
	return nil
}

func decodeOverlayServer(name string, raw json.RawMessage) (ServerConfig, error) {
	if err := ValidateServerName(name); err != nil {
		return ServerConfig{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return ServerConfig{}, fmt.Errorf("must be a JSON object")
	}
	for _, forbidden := range []string{"linked_devices", "linked_installer"} {
		if _, present := fields[forbidden]; present {
			return ServerConfig{}, fmt.Errorf("%q is not allowed in --mcp-config", forbidden)
		}
	}

	var entry overlayServer
	if err := json.Unmarshal(raw, &entry); err != nil {
		return ServerConfig{}, err
	}

	switch entry.Type {
	case "", "stdio", "http":
	case "sse":
		return ServerConfig{}, fmt.Errorf("transport type \"sse\" is not supported; use \"http\" (Streamable HTTP) or \"stdio\"")
	default:
		return ServerConfig{}, fmt.Errorf("unsupported transport type %q (supported: \"stdio\", \"http\")", entry.Type)
	}

	command, err := expandOverlayEnv(entry.Command)
	if err != nil {
		return ServerConfig{}, fmt.Errorf("command: %w", err)
	}
	urlStr, err := expandOverlayEnv(entry.URL)
	if err != nil {
		return ServerConfig{}, fmt.Errorf("url: %w", err)
	}
	var args []string
	if entry.Args != nil {
		args = make([]string, len(entry.Args))
		for i, a := range entry.Args {
			expanded, err := expandOverlayEnv(a)
			if err != nil {
				return ServerConfig{}, fmt.Errorf("args[%d]: %w", i, err)
			}
			args[i] = expanded
		}
	}

	env, err := expandOverlayMap("env", entry.Env)
	if err != nil {
		return ServerConfig{}, err
	}
	headers, err := expandOverlayMap("headers", entry.Headers)
	if err != nil {
		return ServerConfig{}, err
	}

	cfg := ServerConfig{
		Type:       entry.Type,
		Command:    command,
		Args:       args,
		Env:        env,
		URL:        urlStr,
		Headers:    headers,
		OAuth:      cloneOAuthConfig(entry.OAuth),
		AlwaysLoad: append([]string(nil), entry.AlwaysLoad...),
		Sampling:   cloneSamplingConfig(entry.Sampling),
	}
	if cfg.Type == "stdio" && cfg.URL != "" {
		return ServerConfig{}, fmt.Errorf("stdio transport cannot specify url")
	}
	if err := cfg.Validate(); err != nil {
		return ServerConfig{}, err
	}
	return cfg, nil
}

// expandOverlayMap expands embedded ${VAR} / ${VAR:-default} references in
// env or header values (e.g. "Bearer ${TOKEN}"), as Claude's .mcp.json does.
// Values that are a whole deferred reference (${VAR}, op://, file://, srv://,
// $(...)) are kept for connect-time resolution like mcp.json.
func expandOverlayMap(field string, values map[string]string) (map[string]string, error) {
	if values == nil {
		return nil, nil
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		if config.IsDeferredReference(value) {
			out[key] = value
			continue
		}
		expanded, err := expandOverlayEnv(value)
		if err != nil {
			return nil, fmt.Errorf("%s[%q]: %w", field, key, err)
		}
		out[key] = expanded
	}
	return out, nil
}

// expandOverlayEnv expands ${VAR} and ${VAR:-default} references at parse time.
// Unset variables without a default return an error naming the variable.
func expandOverlayEnv(s string) (string, error) {
	if !strings.Contains(s, "${") {
		return s, nil
	}
	var b strings.Builder
	b.Grow(len(s))
	rest := s
	for {
		start := strings.Index(rest, "${")
		if start < 0 {
			b.WriteString(rest)
			return b.String(), nil
		}
		b.WriteString(rest[:start])
		rest = rest[start+2:]
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			b.WriteString("${")
			b.WriteString(rest)
			return b.String(), nil
		}
		expr := rest[:end]
		rest = rest[end+1:]
		name, def, hasDefault := strings.Cut(expr, ":-")
		if !isOverlayEnvVarName(name) {
			b.WriteString("${")
			b.WriteString(expr)
			b.WriteByte('}')
			continue
		}
		val, ok := os.LookupEnv(name)
		if hasDefault {
			if !ok || val == "" {
				b.WriteString(def)
			} else {
				b.WriteString(val)
			}
			continue
		}
		if !ok {
			return "", fmt.Errorf("environment variable %q is not set", name)
		}
		b.WriteString(val)
	}
}

func isOverlayEnvVarName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

// Names returns a sorted list of server names in the overlay. It is nil-safe.
func (o *ConfigOverlay) Names() []string {
	if o == nil || len(o.Servers) == 0 {
		return nil
	}
	names := make([]string, 0, len(o.Servers))
	for name := range o.Servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ServerSource reports whether name is defined in the overlay and, if recorded,
// where it came from. It is nil-safe.
func (o *ConfigOverlay) ServerSource(name string) (OverlaySource, bool) {
	if o == nil {
		return OverlaySource{}, false
	}
	if _, ok := o.Servers[name]; !ok {
		return OverlaySource{}, false
	}
	return o.sources[name], true
}

func cloneOAuthConfig(src *OAuthConfig) *OAuthConfig {
	if src == nil {
		return nil
	}
	cp := *src
	cp.Scopes = cloneScopes(src.Scopes)
	return &cp
}

func cloneSamplingConfig(src *SamplingConfig) *SamplingConfig {
	if src == nil {
		return nil
	}
	cp := *src
	if src.Enabled != nil {
		v := *src.Enabled
		cp.Enabled = &v
	}
	return &cp
}

func cloneServerConfig(server ServerConfig) ServerConfig {
	cp := server
	cp.AlwaysLoad = append([]string(nil), server.AlwaysLoad...)
	cp.Args = append([]string(nil), server.Args...)
	cp.Headers = cloneStringMap(server.Headers)
	cp.Env = cloneStringMap(server.Env)
	cp.OAuth = cloneOAuthConfig(server.OAuth)
	cp.Sampling = cloneSamplingConfig(server.Sampling)
	if server.proxy != nil {
		binding := *server.proxy
		cp.proxy = &binding
	}
	return cp
}

func cloneConfigOverlay(o *ConfigOverlay) *ConfigOverlay {
	if o == nil {
		return nil
	}
	cp := &ConfigOverlay{
		Servers: make(map[string]ServerConfig, len(o.Servers)),
		Strict:  o.Strict,
		sources: make(map[string]OverlaySource, len(o.sources)),
	}
	for name, cfg := range o.Servers {
		cp.Servers[name] = cloneServerConfig(cfg)
	}
	for name, src := range o.sources {
		cp.sources[name] = src
	}
	return cp
}

// SetConfigOverlay attaches a per-invocation overlay to the manager without
// modifying its policy identity. Subsequent LoadConfig calls merge (or in
// strict mode substitute) this overlay.
func (m *Manager) SetConfigOverlay(o *ConfigOverlay) {
	m.mu.Lock()
	m.overlay = cloneConfigOverlay(o)
	m.mu.Unlock()
}

// HasConfigOverlay reports whether an overlay is attached to this manager.
func (m *Manager) HasConfigOverlay() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.overlay != nil
}

// OverlayNames returns a sorted list of server names supplied by the overlay.
func (m *Manager) OverlayNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.overlay.Names()
}

// StrictConfig reports whether the manager is configured in --strict-mcp-config
// mode (ignoring global mcp.json).
func (m *Manager) StrictConfig() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.overlay != nil && m.overlay.Strict
}

// OverlayServerSource reports whether name comes from the attached overlay and
// returns its recorded source metadata.
func (m *Manager) OverlayServerSource(name string) (OverlaySource, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.overlay.ServerSource(name)
}

// OverlaySelection returns the overlay server names present in a
// comma-separated MCP selection, in selection order. It is nil-safe.
func (m *Manager) OverlaySelection(selection string) []string {
	if m == nil {
		return nil
	}
	overlay := make(map[string]bool)
	for _, name := range m.OverlayNames() {
		overlay[name] = true
	}
	var active []string
	for _, name := range strings.Split(selection, ",") {
		if name = strings.TrimSpace(name); overlay[name] {
			active = append(active, name)
		}
	}
	return active
}

// StripOverlaySelection removes overlay server names from a comma-separated
// MCP selection string, returning a sorted, deduplicated durable selection.
func (m *Manager) StripOverlaySelection(selection string) string {
	if m == nil {
		return selection
	}
	overlayNames := m.OverlayNames()
	if len(overlayNames) == 0 {
		return selection
	}
	drop := make(map[string]bool, len(overlayNames))
	for _, name := range overlayNames {
		drop[name] = true
	}
	seen := make(map[string]bool)
	var kept []string
	for _, raw := range strings.Split(selection, ",") {
		name := strings.TrimSpace(raw)
		if name == "" || drop[name] || seen[name] {
			continue
		}
		seen[name] = true
		kept = append(kept, name)
	}
	sort.Strings(kept)
	return strings.Join(kept, ",")
}
