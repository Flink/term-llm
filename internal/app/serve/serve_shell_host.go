package serve

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	serveshell "github.com/term-llm/term-llm/internal/app/serve/shell"
	"github.com/term-llm/term-llm/internal/session"
	"github.com/term-llm/term-llm/internal/tools"
)

func (s *serveServer) shellSessionExists(sessionID string) bool {
	if s == nil || s.store == nil {
		return false
	}
	sess, err := s.store.Get(context.Background(), sessionID)
	return err == nil && sess != nil
}

func (s *serveServer) resolveShellCWD(ctx context.Context, sessionID string) (string, error) {
	if s.store == nil {
		return "", os.ErrNotExist
	}
	sess, err := s.store.Get(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if sess == nil {
		return "", os.ErrNotExist
	}
	var binding serveWorkspaceBinding
	if strings.TrimSpace(sess.ProjectID) != "" {
		binding, err = s.resolvePersistedProjectWorkspace(ctx, *sess)
	} else {
		binding, err = s.resolveWorkspace(ctx, serveWorkspaceRequest{
			SessionID: sessionID, FirstPartyUI: true, AllowNoProject: true,
		})
	}
	if err != nil {
		return "", err
	}
	cwd := strings.TrimSpace(binding.RuntimeDir)
	if cwd == "" {
		cwd = strings.TrimSpace(sess.WorktreeDir)
	}
	if cwd == "" {
		cwd = strings.TrimSpace(sess.CWD)
	}
	if cwd == "" {
		cwd = strings.TrimSpace(s.startupDir)
	}
	if cwd == "" {
		return "", errors.New("session workspace is unavailable")
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return "", fmt.Errorf("inspect session workspace: %w", err)
	}
	if !info.IsDir() {
		return "", errors.New("session workspace is not a directory")
	}
	absolute, err := filepath.Abs(cwd)
	if err != nil {
		return "", fmt.Errorf("resolve session workspace: %w", err)
	}
	return absolute, nil
}

func collaborativeShellRuntimeAvailable(rt *serveRuntime) (bool, string) {
	if rt == nil || rt.toolMgr == nil || rt.toolMgr.Registry == nil {
		return false, "shell tool is unavailable"
	}
	if rt.provider == nil || !rt.provider.Capabilities().ToolCalls {
		return false, "active provider does not support tool calls"
	}
	if !rt.toolMgr.Registry.HasVisibleShell() {
		return false, "shell tool is not available to the active agent"
	}
	routing, controllerInstalled := rt.toolMgr.Registry.CollaborativeShellRouting()
	if routing != tools.ShellRoutingControllerRequired || !controllerInstalled {
		return false, "shared shell controller is unavailable"
	}
	for _, spec := range rt.toolMgr.GetSpecs() {
		if spec.Name == tools.ShellToolName {
			return true, ""
		}
	}
	return false, "shell tool is filtered from the active agent"
}

func (s *serveServer) collaborativeShellRuntime(ctx context.Context, sessionID string) (*serveRuntime, bool, string) {
	if s == nil || s.sessionMgr == nil {
		return nil, false, "shell runtime is unavailable"
	}
	// Snapshotting collaboration must never wait for rt.mu: shell SSE/create may
	// run while a response owns it. Existing runtimes are already fully wired;
	// enable's idle mutation guard below revalidates identity and exclusivity.
	if existing, ok := s.sessionMgr.Get(sessionID); ok && existing != nil {
		agentName := s.requestedRuntimeAgent(ctx, sessionID, "")
		if !runtimeHasAgent(existing, agentName) {
			if existing.hasActiveRun() {
				return existing, false, "active agent runtime is changing"
			}
		} else if available, reason := collaborativeShellRuntimeAvailable(existing); available {
			return existing, true, ""
		} else {
			return existing, false, reason
		}
	}
	rt, _, err := s.runtimeForRequest(ctx, sessionID)
	if err != nil {
		return rt, false, "shell runtime is unavailable"
	}
	available, reason := collaborativeShellRuntimeAvailable(rt)
	return rt, available, reason
}

func (s *serveServer) collaborationSnapshotForStore(shell *serveShell, toolAvailable bool, capabilityReason ...string) serveShellCollaborationSnapshot {
	reason := ""
	if len(capabilityReason) > 0 {
		reason = capabilityReason[0]
	}
	supported := session.SupportsBatchTranscriptWriter(s.store)
	if !supported {
		reason = "session store cannot atomically persist terminal activity"
	}
	return shell.UpdateCollaborationCapability(toolAvailable, supported, reason)
}

func (s *serveServer) ShellCollaborationSnapshot(ctx context.Context, sessionID string, shell *serveShell) serveShellCollaborationSnapshot {
	_, available, reason := s.collaborativeShellRuntime(ctx, sessionID)
	return s.collaborationSnapshotForStore(shell, available, reason)
}

func (s *serveServer) EnableShellCollaboration(ctx context.Context, sessionID string, shell *serveShell, shellID string, reply func(serveShellCollaborationSnapshot, error)) {
	// Runtime initialization precedes the idle guard by contract, but durable
	// response ownership is already authoritative and must reject without waiting
	// or writing probe bytes.
	if s.responseRuns != nil && s.responseRuns.activeRunID(sessionID) != "" {
		reply(s.ShellCollaborationSnapshot(ctx, sessionID, shell), tools.NewCollaborativeShellError("session_busy", "a response is active"))
		return
	}
	rt, available, reason := s.collaborativeShellRuntime(ctx, sessionID)
	if !available {
		reply(s.collaborationSnapshotForStore(shell, false, reason), tools.NewCollaborativeShellError("shell_tool_unavailable", reason))
		return
	}
	lockedRT, unlock, err := s.sessionMgr.lockIdleMetadataMutation(sessionID)
	if err != nil {
		reply(s.collaborationSnapshotForStore(shell, true), tools.NewCollaborativeShellError("session_busy", "a response is active"))
		return
	}
	defer unlock()
	if lockedRT != nil && lockedRT != rt {
		reply(s.collaborationSnapshotForStore(shell, true), tools.NewCollaborativeShellError("runtime_changed", "active agent runtime changed"))
		return
	}
	if ok, reason := collaborativeShellRuntimeAvailable(rt); !ok {
		reply(s.collaborationSnapshotForStore(shell, false, reason), tools.NewCollaborativeShellError("shell_tool_unavailable", reason))
		return
	}
	if !session.SupportsBatchTranscriptWriter(s.store) {
		reply(s.collaborationSnapshotForStore(shell, true), tools.NewCollaborativeShellError("unsupported_store", "session store cannot atomically persist terminal activity"))
		return
	}
	snapshot, enabled, err := shell.BeginEnableCollaboration()
	if err != nil {
		reply(s.collaborationSnapshotForStore(shell, true), err)
		return
	}
	if enabled {
		reply(snapshot, nil)
		return
	}

	probeCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	err = shell.Probe(probeCtx)
	cancel()
	if err != nil {
		reply(s.collaborationSnapshotForStore(shell, true), tools.NewCollaborativeShellError("shell_not_synchronized", "shared shell synchronization probe failed"))
		return
	}
	snapshot, err = shell.FinishEnableCollaboration(shellID)
	if err != nil {
		reply(s.collaborationSnapshotForStore(shell, true), err)
		return
	}
	reply(snapshot, nil)
	return
}

func (s *serveServer) ShellEnabled() bool { return s.cfg.ui }
func (s *serveServer) ShellWorkspaceError(w http.ResponseWriter, err error) {
	writeWorkspaceError(w, err)
}

func (s *serveServer) ShellSessionExists(id string) bool { return s.shellSessionExists(id) }
func (s *serveServer) ShellCWD(ctx context.Context, id string) (string, error) {
	return s.resolveShellCWD(ctx, id)
}
func (s *serveServer) ShellContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.contextWithShutdown(ctx)
}

var _ serveshell.Host = (*serveServer)(nil)
