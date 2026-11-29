package mcpweb

import (
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/mcphttp"
)

func toolResult(out core.ToolOutput) mcphttp.ToolResult {
	return mcphttp.ToolResult{Content: out.Content, IsError: out.IsError || out.TimedOut}
}
