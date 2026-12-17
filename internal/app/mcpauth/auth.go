package mcpauth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/mcp"
	mcpoauth "github.com/term-llm/term-llm/internal/mcp/oauth"
	internalauth "github.com/term-llm/term-llm/internal/oauth"
)

// LoginOptions configures an MCP OAuth login run.
type LoginOptions struct {
	Force           bool
	NoBrowser       bool
	MCPConfigs      []string
	StrictMCPConfig bool
}

// LogoutOptions configures an MCP OAuth logout run.
type LogoutOptions struct {
	LocalOnly       bool
	MCPConfigs      []string
	StrictMCPConfig bool
}

// LoadManager constructs and loads an MCP manager with an optional overlay.
func LoadManager(configs []string, strict bool) (*mcp.Manager, error) {
	overlay, err := mcp.ParseConfigOverlay(configs, strict)
	if err != nil {
		return nil, err
	}
	manager := mcp.NewManager()
	if overlay != nil {
		manager.SetConfigOverlay(overlay)
	}
	if err := manager.LoadConfig(); err != nil {
		return nil, fmt.Errorf("load MCP config: %w", err)
	}
	return manager, nil
}

// Login runs the OAuth sign-in flow for a configured or overlay MCP server.
func Login(ctx context.Context, name string, opts LoginOptions, stdout, stderr io.Writer) error {
	manager, err := LoadManager(opts.MCPConfigs, opts.StrictMCPConfig)
	if err != nil {
		return err
	}
	statuses := manager.AuthStatuses()
	status, ok := statuses[name]
	if !ok {
		return fmt.Errorf("unknown MCP server: %s", name)
	}
	if status.State == mcpoauth.AuthNotNeeded {
		return fmt.Errorf("MCP server %s does not use automatic OAuth", name)
	}
	if status.State == mcpoauth.AuthSignedIn && !opts.Force {
		fmt.Fprintln(stdout, "Already signed in")
		return nil
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("start OAuth callback listener: %w", err)
	}
	defer listener.Close()
	redirectURL := "http://" + listener.Addr().String() + "/callback"
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		_, accepted := mcpoauth.CompletePublicCallback(
			r.URL.Query().Get("state"), r.URL.Query().Get("code"),
			r.URL.Query().Get("iss"), r.URL.Query().Get("error"),
		)
		if !accepted {
			http.Error(w, "This authorization callback is invalid, expired, or was already used.", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>Connected</title><main><h1>Connected</h1><p>You can close this window.</p></main>`)
	})
	go func() { _ = server.Serve(listener) }()
	defer server.Shutdown(context.Background())

	startCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	flow, err := manager.StartOAuth(startCtx, name, mcp.OAuthStartOptions{RedirectURL: redirectURL, Force: opts.Force})
	if err != nil {
		return fmt.Errorf("start MCP sign-in: %w", err)
	}
	fmt.Fprintf(stdout, "Open this URL to authorize %s:\n%s\n", name, flow.AuthorizationURL)
	if !opts.NoBrowser {
		if err := internalauth.OpenBrowser(flow.AuthorizationURL); err != nil {
			fmt.Fprintf(stderr, "Could not open a browser: %v\n", err)
		}
	}
	fmt.Fprintln(stdout, "Waiting for authorization…")

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Minute)
	defer waitCancel()
	completed, err := mcpoauth.OwnerFlowCoordinator(flow.ID).Wait(waitCtx, flow.ID)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("authorization timed out")
		}
		return fmt.Errorf("wait for authorization: %w", err)
	}
	switch completed.State {
	case mcpoauth.FlowSucceeded:
		fmt.Fprintf(stdout, "Signed in to %s\n", name)
		return nil
	case mcpoauth.FlowCanceled:
		return fmt.Errorf("authorization canceled")
	case mcpoauth.FlowExpired:
		return fmt.Errorf("authorization timed out")
	default:
		if completed.Error == "" {
			return fmt.Errorf("authorization failed")
		}
		return fmt.Errorf("authorization failed: %s", completed.Error)
	}
}

// Status prints MCP transport and authentication status for one or all servers.
func Status(name string, stdout io.Writer) error {
	manager, err := LoadManager(nil, false)
	if err != nil {
		return err
	}
	statuses := manager.AuthStatuses()
	names := manager.Config().ServerNames()
	if name != "" {
		if _, ok := statuses[name]; !ok {
			return fmt.Errorf("unknown MCP server: %s", name)
		}
		names = []string{name}
	}
	sort.Strings(names)
	for i, srv := range names {
		cfg := manager.Config().Servers[srv]
		status := statuses[srv]
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "%s\n  transport: %s\n  authentication: %s\n", srv, cfg.TransportType(), authStateLabel(status.State))
		if status.Issuer != "" {
			fmt.Fprintf(stdout, "  issuer: %s\n", status.Issuer)
		}
		if len(status.Scopes) > 0 {
			fmt.Fprintf(stdout, "  scopes: %s\n", strings.Join(status.Scopes, " "))
		}
		if !status.ExpiresAt.IsZero() {
			fmt.Fprintf(stdout, "  expires: %s\n", status.ExpiresAt.Local().Format(time.RFC3339))
		}
		if status.StoragePath != "" {
			fmt.Fprintf(stdout, "  storage: %s\n", status.StoragePath)
		}
	}
	return nil
}

func authStateLabel(state mcpoauth.AuthState) string {
	switch state {
	case mcpoauth.AuthNotNeeded:
		return "not needed"
	case mcpoauth.AuthSignedIn:
		return "signed in"
	case mcpoauth.AuthExpired:
		return "expired (refreshable)"
	case mcpoauth.AuthRequired:
		return "needs sign-in"
	case mcpoauth.AuthWaiting:
		return "waiting for browser"
	case mcpoauth.AuthRetry:
		return "temporary refresh failure (retry)"
	default:
		return "signed out"
	}
}

// Logout revokes and removes an MCP OAuth grant.
func Logout(ctx context.Context, name string, opts LogoutOptions, stdout io.Writer) error {
	manager, err := LoadManager(opts.MCPConfigs, opts.StrictMCPConfig)
	if err != nil {
		return err
	}
	logoutCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := manager.LogoutOAuth(logoutCtx, name, opts.LocalOnly); err != nil {
		return fmt.Errorf("sign out of MCP server: %w", err)
	}
	fmt.Fprintf(stdout, "Signed out of %s\n", name)
	return nil
}
