package mcpstart

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/term-llm/term-llm/internal/mcp"
	mcpoauth "github.com/term-llm/term-llm/internal/mcp/oauth"
)

// PrepareOptions configures optional per-invocation overlay behavior for
// PrepareSelection.
type PrepareOptions struct {
	// Overlay is the invocation-scoped MCP overlay, if any.
	Overlay *mcp.ConfigOverlay
	// SkipAutoSelect keeps the overlay in the catalogue (and enforces
	// strict/fatal-load/persistence semantics) without auto-selecting all of
	// its servers (used on chat session switches).
	SkipAutoSelect bool
	// CarryOverlay lists overlay servers still auto-selected (best effort)
	// when SkipAutoSelect is set: the servers active in the previous session
	// of a fresh /new or /clear switch.
	CarryOverlay []string
}

// OverlayLoader wraps base (or Manager.LoadConfig when base is nil) so that
// the given ConfigOverlay is attached before configuration loads.
func OverlayLoader(o *mcp.ConfigOverlay, base ConfigLoader) ConfigLoader {
	if o == nil {
		return base
	}
	return func(m *mcp.Manager) error {
		m.SetConfigOverlay(o)
		if base != nil {
			return base(m)
		}
		return m.LoadConfig()
	}
}

func toNameSet(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

// intersectServerNames returns the normalized names present in both lists.
func intersectServerNames(names, allowed []string) []string {
	keep := toNameSet(allowed)
	var out []string
	for _, name := range names {
		if keep[strings.TrimSpace(name)] {
			out = append(out, strings.TrimSpace(name))
		}
	}
	return NormalizeSelection(out)
}

// excludeServerNames returns a normalized comma-separated list from selection
// with every name in excluded removed.
func excludeServerNames(selection string, excluded []string) string {
	if len(excluded) == 0 {
		return selection
	}
	drop := toNameSet(excluded)
	names := ParseServerList(selection)
	kept := make([]string, 0, len(names))
	for _, name := range names {
		if !drop[name] {
			kept = append(kept, name)
		}
	}
	return strings.Join(NormalizeSelection(kept), ",")
}

// cleanBestEffort filters auto-selected overlay servers against policy and
// configuration, emitting a loud warning for each skipped server.
func cleanBestEffort(manager *mcp.Manager, names []string, warnings io.Writer) []string {
	if len(names) == 0 {
		return nil
	}
	available := toNameSet(manager.AvailableServers())
	var kept []string
	for _, name := range NormalizeSelection(names) {
		if available[name] {
			kept = append(kept, name)
			continue
		}
		if warnings != nil {
			reason := "unavailable or not permitted for this agent"
			if err := manager.CheckAccess(name); err != nil {
				reason = err.Error()
			}
			fmt.Fprintf(warnings, "warning: MCP server %q from --mcp-config skipped: %s\n", name, reason)
		}
	}
	return kept
}

func serverToolCounts(manager *mcp.Manager) map[string]int {
	states := manager.GetAllStates()
	counts := make(map[string]int, len(states))
	for _, st := range states {
		counts[st.Name] = st.ToolCount
	}
	return counts
}

func shellArgIfNeeded(value string) string {
	if value == "" {
		return `""`
	}
	if strings.ContainsAny(value, " \t\n\r'\"\\$`;&|()<>?*[]#") {
		return strconv.Quote(value)
	}
	return value
}

func formatMCPAuthHint(manager *mcp.Manager, name string, status mcpoauth.AuthStatus) (hint string, isCommand bool) {
	src, isOverlay := manager.OverlayServerSource(name)
	if isOverlay && src.Inline {
		return "defined via inline JSON; save to a file to sign in with `term-llm mcp login`", false
	}
	var b strings.Builder
	b.WriteString("term-llm mcp login ")
	if status.State == mcpoauth.AuthSignedIn {
		b.WriteString("--force ")
	}
	if isOverlay {
		if manager.StrictConfig() {
			b.WriteString("--strict-mcp-config ")
		}
		path := src.Path
		if path == "" {
			path = "<path>"
		} else {
			path = shellArgIfNeeded(path)
		}
		b.WriteString("--mcp-config ")
		b.WriteString(path)
		b.WriteByte(' ')
	}
	b.WriteString(name)
	return "`" + b.String() + "`", true
}

func formatAuthRequiredProblem(manager *mcp.Manager, authRequiredServers []string, authStatuses map[string]mcpoauth.AuthStatus) string {
	var cmdHints []string
	var mixedHints []string
	allCommands := true
	for _, name := range authRequiredServers {
		hint, isCmd := formatMCPAuthHint(manager, name, authStatuses[name])
		if isCmd {
			cmdHints = append(cmdHints, hint)
			mixedHints = append(mixedHints, "run "+hint)
		} else {
			allCommands = false
			mixedHints = append(mixedHints, hint)
		}
	}
	if allCommands {
		return fmt.Sprintf("MCP servers need sign-in: %s (run %s)", strings.Join(authRequiredServers, ", "), strings.Join(cmdHints, ", "))
	}
	return fmt.Sprintf("MCP servers need sign-in: %s (%s)", strings.Join(authRequiredServers, ", "), strings.Join(mixedHints, "; "))
}

func checkMCPServerFailuresWithBestEffort(manager *mcp.Manager, serverNames []string, bestEffort map[string]bool, feedback io.Writer, animate, warned bool) ([]string, bool, error) {
	var failedServers []string
	var authRequiredServers []string
	var remaining []string
	var authStatuses map[string]mcpoauth.AuthStatus
	var toolCounts map[string]int
	if len(bestEffort) > 0 {
		toolCounts = serverToolCounts(manager)
	}

	warnSkipped := func(name, reason string) {
		if feedback == nil {
			return
		}
		if animate && !warned {
			fmt.Fprintln(feedback)
			warned = true
		}
		fmt.Fprintf(feedback, "warning: MCP server %q from --mcp-config skipped: %s\n", name, reason)
	}

	for _, name := range serverNames {
		status, err := manager.ServerStatus(name)
		switch status {
		case mcp.StatusAuthRequired:
			if bestEffort[name] {
				if authStatuses == nil {
					authStatuses = manager.AuthStatuses()
				}
				hint, isCmd := formatMCPAuthHint(manager, name, authStatuses[name])
				_ = manager.Disable(name)
				if isCmd {
					warnSkipped(name, fmt.Sprintf("needs sign-in (run %s)", hint))
				} else {
					warnSkipped(name, fmt.Sprintf("needs sign-in (%s)", hint))
				}
				continue
			}
			authRequiredServers = append(authRequiredServers, name)
			continue
		case mcp.StatusFailed:
			errMsg := formatStartupFailureError(err)
			if bestEffort[name] {
				_ = manager.Disable(name)
				warnSkipped(name, errMsg)
				continue
			}
			failedServers = append(failedServers, fmt.Sprintf("%s (%s)", name, errMsg))
			continue
		case mcp.StatusReady:
			if bestEffort[name] && toolCounts[name] == 0 {
				_ = manager.Disable(name)
				warnSkipped(name, "server exposed no tools")
				continue
			}
		}
		remaining = append(remaining, name)
	}

	var problems []string
	if len(failedServers) > 0 {
		problems = append(problems, "MCP servers failed to start: "+strings.Join(failedServers, "; "))
	}
	if len(authRequiredServers) > 0 {
		if authStatuses == nil {
			authStatuses = manager.AuthStatuses()
		}
		problems = append(problems, formatAuthRequiredProblem(manager, authRequiredServers, authStatuses))
	}
	if len(problems) == 0 {
		return remaining, warned, nil
	}
	if animate && !warned && feedback != nil {
		fmt.Fprintln(feedback)
		warned = true
	}
	return nil, warned, errors.New(strings.Join(problems, "; "))
}

func formatStartupFailureError(err error) string {
	if err == nil {
		return "unknown error"
	}
	errMsg := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		return "startup timed out: " + errMsg
	}
	return errMsg
}
