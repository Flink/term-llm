package tools

import "github.com/term-llm/term-llm/internal/llm/core"

// ApprovalGoverned classifies built-in tool names for approval status before
// instances are available. Unknown names are treated conservatively; runtime
// callers should use the registered implementation when possible.
func ApprovalGoverned(name string) bool {
	switch name {
	case core.WebSearchToolName, core.ReadURLToolName, RunAgentScriptToolName,
		CodeModeToolName, CodeExecToolName, CodeWaitToolName, CodeCancelToolName:
		// Search/fetch use no local approvals, configured scripts use install
		// trust, and code-mode calls retain each underlying tool's approvals.
		return false
	case UIGetSourceToolName:
		return true // Extraction writes to an approval-checked path.
	}
	descriptor := lookupBuiltin(name)
	if descriptor == nil {
		return true
	}
	switch descriptor.Policy {
	case KindEdit, KindExecute, KindImage:
		return true
	case KindRead, KindSearch:
		// Path-scoped reads and searches prompt when the path is not already
		// authorised; other read-only tools (session listings, goal reads) never do.
		return descriptor.pathCapable
	case KindAgent:
		// Spawning or queueing work runs another agent whose tools can inherit
		// this conversation's approval transport. Controlling existing children
		// (wait/continue/cancel/list) cannot.
		return descriptor.Name == SpawnAgentToolName || descriptor.Name == QueueAgentToolName
	case KindSessionState:
		return descriptor.Name == ManageWorkspaceToolName
	case KindSkill, KindInteractive:
		// Skill activation and questions are not approval-gated themselves.
		return false
	}
	return true
}

// AnyApprovalGoverned reports whether any named tool can be approval-governed.
func AnyApprovalGoverned(names []string) bool {
	for _, name := range names {
		if ApprovalGoverned(name) {
			return true
		}
	}
	return false
}
