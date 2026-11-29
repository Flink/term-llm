package serve

import (
	"context"

	"github.com/term-llm/term-llm/internal/app/serve/mcpweb"
)

// Run starts serve from captured invocation values without exposing host test seams.
func Run(ctx context.Context, opts *Options, platforms []string, invocation Invocation) error {
	return runServeWith(ctx, serveDeps{Invocation: invocation}, opts, platforms)
}

// RunMCP starts the MCP surface with its deferred approval resolver.
func RunMCP(ctx context.Context, opts *mcpweb.ToolOptions, args []string, invocation MCPInvocation) error {
	return runServeMCPWithOptions(ctx, invocation, args, opts)
}
