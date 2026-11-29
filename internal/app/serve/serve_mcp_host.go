package serve

import (
	"context"

	"github.com/term-llm/term-llm/internal/app/serve/mcpweb"
)

type mcpToolHostAdapter struct{}

func (mcpToolHostAdapter) GenerateMCPToken() (string, error) { return generateServeToken() }

func MCPAllToolNames() []string { return mcpweb.MCPAllToolNames() }

func runServeMCPWithOptions(ctx context.Context, invocation MCPInvocation, args []string, opts *mcpweb.ToolOptions) error {
	host := mcpweb.NewToolServer(mcpweb.ToolInvocation{Stdout: invocation.Stdout, Stderr: invocation.Stderr, ResolveApproval: invocation.ResolveApproval}, mcpToolHostAdapter{})
	return host.Run(ctx, args, opts)
}
