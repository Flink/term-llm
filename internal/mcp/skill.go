package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// SkillLoader connects configured servers and returns a model-facing note
// only for failures. The host owns policy, discovery and connection lifetime.
type SkillLoader func(context.Context, []string) string

func (load SkillLoader) Notes(ctx context.Context, names []string) string {
	if len(names) == 0 {
		return ""
	}
	if load == nil {
		return LoadSkillMCP(ctx, nil, names)
	}
	return load(ctx, names)
}

// LoadSkillMCP keeps partial successes usable and reports failures in order.
func LoadSkillMCP(ctx context.Context, mgr *Manager, names []string) string {
	var unique []string
	seen := make(map[string]bool)
	for _, name := range names {
		if !seen[name] {
			unique = append(unique, name)
			seen[name] = true
		}
	}
	var failures map[string]string
	if mgr != nil {
		failures = mgr.Ensure(ctx, unique)
	}
	var note strings.Builder
	for _, name := range unique {
		reason := failures[name]
		if mgr == nil {
			reason = "unavailable in this session"
		}
		if reason != "" {
			fmt.Fprintf(&note, "\n\nCould not load MCP server %q: %s.", name, reason)
		}
	}
	return note.String()
}

// SkillMCPFor binds the session's existing manager without changing selection.
func SkillMCPFor(mgr *Manager) SkillLoader {
	return func(ctx context.Context, names []string) string { return LoadSkillMCP(ctx, mgr, names) }
}

// LoadSharedSkillMCP limits device requests to connections shared with that device.
func (mgr *Manager) LoadSharedSkillMCP(ctx context.Context, installer string, names []string) string {
	// Check both the current disk policy and the actual connection snapshot.
	if err := mgr.EnsureConfig(); err != nil {
		return LoadSkillMCP(ctx, nil, names)
	}
	cfg, err := LoadConfig()
	if err != nil {
		return LoadSkillMCP(ctx, nil, names)
	}

	shared := mgr.LinkedDeviceServers(installer)
	var allowed, denied []string
	for _, name := range names {
		if slices.Contains(shared, name) && cfg.Servers[name].AvailableToDevice(installer) {
			allowed = append(allowed, name)
		} else {
			denied = append(denied, name)
		}
	}
	return LoadSkillMCP(ctx, mgr, allowed) + LoadSkillMCP(ctx, nil, denied)
}
