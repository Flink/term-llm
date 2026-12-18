package mcpstart

import (
	"context"
	"io"

	"github.com/term-llm/term-llm/internal/llm/engine"
	"github.com/term-llm/term-llm/internal/mcp"
	"github.com/term-llm/term-llm/internal/tooldiscovery"
)

// SkillManager installs discovery before the first model turn even when no
// server is selected. Neither configuration nor connections are opened yet.
func SkillManager(identity string, load ConfigLoader, opts MCPOptions, eng *engine.Engine) (*mcp.Manager, error) {
	if load == nil {
		load = (*mcp.Manager).LoadConfig
	}
	mgr := mcp.NewLazyManager(OverlayLoader(opts.Overlay, load), mcp.WithPolicyIdentity(identity))
	if opts.Provider != nil {
		mgr.SetSamplingProvider(opts.Provider, opts.Model, opts.YoloMode)
	}
	if _, err := tooldiscovery.NewPlanner(opts.ToolDiscovery, mgr, eng); err != nil {
		return nil, err
	}
	return mgr, nil
}

// EnableWithSkills starts the selected servers as usual. With no selection,
// skills still need a planner before the first model request, but no I/O.
func (p *PreparedSelection) EnableWithSkills(ctx context.Context, eng *engine.Engine, warnings io.Writer, opts MCPOptions, skills bool) (*mcp.Manager, error) {
	mgr, err := p.Enable(ctx, eng, warnings, &opts)
	if err != nil || mgr != nil || !skills {
		return mgr, err
	}
	return SkillManager(opts.PolicyIdentity, opts.LoadConfig, opts, eng)
}
