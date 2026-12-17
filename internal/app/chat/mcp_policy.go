package chat

import (
	"context"
	"fmt"
	"io"

	"github.com/term-llm/term-llm/internal/app/runtime/mcpstart"
	"github.com/term-llm/term-llm/internal/mcp"
	"github.com/term-llm/term-llm/internal/session"
)

func resolveChatMCPOverlay(opts *Options) (*mcp.ConfigOverlay, error) {
	if opts.MCPOverlay != nil {
		return opts.MCPOverlay, nil
	}
	overlay, err := mcp.ParseConfigOverlay(opts.MCPConfigs, opts.StrictMCPConfig)
	if err != nil {
		return nil, err
	}
	opts.MCPOverlay = overlay
	return overlay, nil
}

func prepareChatExplicitMCP(opts Options, identity string, warnings io.Writer, load mcpstart.ConfigLoader, overlay *mcp.ConfigOverlay) (*mcpstart.PreparedSelection, error) {
	if !opts.Changed.MCP {
		return nil, nil
	}
	return mcpstart.PrepareSelection(identity, opts.MCP, true, warnings, load, mcpstart.PrepareOptions{Overlay: overlay})
}

func ensureChatMCPManager(prepared *mcpstart.PreparedSelection, identity string, warnings io.Writer, load mcpstart.ConfigLoader, overlay *mcp.ConfigOverlay) (*mcp.Manager, error) {
	if prepared.Manager != nil {
		return prepared.Manager, nil
	}
	// Even with no selected servers, commands, completions and the status
	// indicator need the configured catalogue before the first UI event.
	mcpManager := mcp.NewUnloadedManager(mcp.WithPolicyIdentity(identity))
	if overlay != nil {
		mcpManager.SetConfigOverlay(overlay)
	}
	if load == nil {
		load = (*mcp.Manager).LoadConfig
	}
	if err := load(mcpManager); err != nil {
		if overlay != nil || mcpManager.HasConfigOverlay() {
			return nil, fmt.Errorf("load MCP config: %w", err)
		}
		if warnings != nil {
			fmt.Fprintf(warnings, "warning: failed to load MCP config: %v\n", err)
		}
	}
	return mcpManager, nil
}

// prepareChatMCP persists only a successfully loaded selection (or an explicit
// empty override) and excludes overlay server names. Strict overlays never
// rewrite stored session state.
func prepareChatMCP(ctx context.Context, prepared *mcpstart.PreparedSelection, store session.Store, sess *session.Session) (string, error) {
	if prepared.CanPersist() && sess != nil && sess.MCP != prepared.Durable {
		sess.MCP = prepared.Durable
		if err := store.Update(ctx, sess); err != nil {
			return "", fmt.Errorf("save cleaned MCP selection: %w", err)
		}
	}
	return prepared.Active, nil
}
