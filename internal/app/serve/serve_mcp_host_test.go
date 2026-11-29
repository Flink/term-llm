package serve

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	runapproval "github.com/term-llm/term-llm/internal/app/runtime/approval"
	"github.com/term-llm/term-llm/internal/app/serve/mcpweb"
	"github.com/term-llm/term-llm/internal/config"
)

func TestServeMCPOptionsValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		opts mcpweb.ToolOptions
		want string
	}{
		{"tools required", mcpweb.ToolOptions{}, "--tools is required"},
		{"port range", mcpweb.ToolOptions{Tools: "all", Port: 0}, "invalid --port"},
		{"edit format", mcpweb.ToolOptions{Tools: "all", Port: 8080, EditFormat: "unknown"}, "invalid --edit-format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := RunMCP(context.Background(), &tc.opts, nil, MCPInvocation{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RunMCP() = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestServeMCPValidationConfigApprovalOrder(t *testing.T) {
	approvalFailure := errors.New("deferred approval failure")
	for _, tc := range []struct {
		name, config, tools, want string
		resolve                   func(*config.Config) (runapproval.ResolvedMode, error)
		wantResolver              bool
	}{
		{
			name: "validation before config", config: "serve: [", want: "--tools is required",
			resolve: func(*config.Config) (runapproval.ResolvedMode, error) {
				t.Fatal("resolver called after validation failure")
				return runapproval.ResolvedMode{}, nil
			},
		},
		{
			name: "config before approval", config: "serve: [", tools: "all", want: "failed to read config:",
			resolve: func(*config.Config) (runapproval.ResolvedMode, error) {
				t.Fatal("resolver called after config failure")
				return runapproval.ResolvedMode{}, nil
			},
		},
		{
			name: "approval after config", config: "default_provider: debug\n", tools: "all", want: approvalFailure.Error(), wantResolver: true,
			resolve: func(*config.Config) (runapproval.ResolvedMode, error) {
				return runapproval.ResolvedMode{}, approvalFailure
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeServeContractConfig(t, tc.config)
			called := false
			invocation := MCPInvocation{Stdout: io.Discard, Stderr: io.Discard, ResolveApproval: func(cfg *config.Config) (runapproval.ResolvedMode, error) {
				called = true
				return tc.resolve(cfg)
			}}
			opts := mcpweb.ToolOptions{Tools: tc.tools, Host: "127.0.0.1", Port: 8080, EditFormat: "edit_file"}
			err := RunMCP(context.Background(), &opts, nil, invocation)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("MCP startup error = %v, want %q", err, tc.want)
			}
			if called != tc.wantResolver {
				t.Fatalf("approval resolver called = %v, want %v", called, tc.wantResolver)
			}
		})
	}
}
