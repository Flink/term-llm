package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/mcp"
)

func TestActivateSkillLoadsMCPOnlyOnActivation(t *testing.T) {
	registry := toolTestSkillRegistry(t, map[string]string{"lookup": `---
name: lookup
description: Lookup a customer
mcp: [hubspot, stripe]
---
Lookup instructions
`})
	tool := NewActivateSkillTool(registry, nil)
	var calls int
	tool.SetSkillMCPLoader(func(ctx context.Context, names []string) string {
		calls++
		if strings.Join(names, ",") != "hubspot,stripe" {
			t.Fatalf("servers: %v", names)
		}
		return mcp.LoadSkillMCP(ctx, mcp.NewManagerWithConfig(nil), names)
	})
	if calls != 0 {
		t.Fatal("discovery started servers")
	}
	result, err := tool.Execute(t.Context(), []byte(`{"name":"lookup"}`))
	if err != nil || calls != 1 || !strings.Contains(result.Content, "Lookup instructions") || !strings.Contains(result.Content, `Could not load MCP server "hubspot": not configured.`) || !strings.Contains(result.Content, `"stripe"`) {
		t.Fatalf("activate: calls=%d err=%v response=%q", calls, err, result.Content)
	}
}
