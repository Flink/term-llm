package mcpstart

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm/engine"
	"github.com/term-llm/term-llm/internal/mcp"
	runpkg "github.com/term-llm/term-llm/internal/run"
	"github.com/term-llm/term-llm/internal/skills"
	"github.com/term-llm/term-llm/internal/testutil/mcptest"
	"github.com/term-llm/term-llm/internal/tools"
)

func TestSkillMCPFromEmptySelection(t *testing.T) {
	server := mcp.ServerConfig{Command: os.Args[0], Env: map[string]string{mcptest.ChildEnv: "1"}}
	mcptest.WriteConfig(t, map[string]mcp.ServerConfig{"greeter": server, "other": server, "restricted": server})
	root := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "term-llm")
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte("mcp: {servers: {restricted: {agents: [admin]}}}"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "skills", "welcome")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: welcome\ndescription: Welcome someone\nmcp: [greeter, restricted, absent]\n---\nGive a greeting."), 0600); err != nil {
		t.Fatal(err)
	}
	setup, err := skills.NewSetup(&config.SkillsConfig{Enabled: true, AutoInvoke: true})
	if err != nil || setup == nil {
		t.Fatalf("setup: %v", err)
	}
	eng := engine.NewEngine(nil, engine.NewToolRegistry())
	tool := tools.NewActivateSkillTool(setup.Registry, nil)
	if err := eng.Tools().Register(tool); err != nil {
		t.Fatal(err)
	}
	mgr, err := SkillManager("reader", nil, MCPOptions{}, eng)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.StopAll()
	runpkg.BindSkillMCP(t.Context(), eng, setup, mcp.SkillMCPFor(mgr))
	if mgr.Config() != nil || len(mgr.EnabledServers()) != 0 {
		t.Fatal("binding a skill read the catalogue or started a server")
	}
	out, err := tool.Execute(t.Context(), []byte(`{"name":"welcome"}`))
	if err != nil || out.IsError || !strings.Contains(out.Content, "Give a greeting.") || !strings.Contains(out.Content, `"restricted": access denied`) || !strings.Contains(out.Content, `"absent": not configured`) {
		t.Fatalf("activation: %v, %s", err, out.Content)
	}
	if got := mgr.EnabledServers(); !slices.Equal(got, []string{"greeter"}) {
		t.Fatalf("enabled: %v", got)
	}
	greet, ok := eng.Tools().Get("greeter__greet")
	if !ok {
		t.Fatal("no tool installed after activation")
	}
	result, err := greet.Execute(t.Context(), []byte(`{"name":"Sam"}`))
	if err != nil || result.IsError || !strings.Contains(result.Content, "hi Sam") {
		t.Fatalf("tool call: %v %s", err, result.Content)
	}
}
