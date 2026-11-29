package shell

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/tools"
)

func (s *Endpoints) HandleCollaboration(host Host, w http.ResponseWriter, r *http.Request, sessionID string) {
	var req collaborationRequest
	if !decodeServeShellJSON(w, r, &req) {
		return
	}
	manager, err := s.Manager(host.ShellSessionExists)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	shell, err := manager.Get(sessionID, strings.TrimSpace(req.ShellID))
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	shell.LockCollaboration()
	defer shell.UnlockCollaboration()
	if !req.Enabled {
		if err := shell.DisableCollaboration(r.Context()); err != nil {
			writeCollaborativeShellHTTPError(w, err, host.ShellCollaborationSnapshot(r.Context(), sessionID, shell))
			return
		}
		wire.WriteJSON(w, http.StatusOK, host.ShellCollaborationSnapshot(r.Context(), sessionID, shell))
		return
	}

	// The host replies while its idle-runtime guard is still held. Keep the
	// write inside that guard, and the outer shell collaboration lock.
	host.EnableShellCollaboration(r.Context(), sessionID, shell, strings.TrimSpace(req.ShellID), func(snapshot CollaborationSnapshot, err error) {
		if err != nil {
			writeCollaborativeShellHTTPError(w, err, snapshot)
			return
		}
		wire.WriteJSON(w, http.StatusOK, snapshot)
	})
}

func (s *Endpoints) HandleInterrupt(host Host, w http.ResponseWriter, r *http.Request, sessionID string) {
	var req interruptRequest
	if !decodeServeShellJSON(w, r, &req) {
		return
	}
	manager, err := s.Manager(host.ShellSessionExists)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	shell, err := manager.Get(sessionID, strings.TrimSpace(req.ShellID))
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	if err := shell.InterruptCommand(r.Context(), strings.TrimSpace(req.CommandID)); err != nil {
		writeCollaborativeShellHTTPError(w, err, host.ShellCollaborationSnapshot(r.Context(), sessionID, shell))
		return
	}
	wire.WriteJSON(w, http.StatusOK, host.ShellCollaborationSnapshot(r.Context(), sessionID, shell))
}

func writeCollaborativeShellHTTPError(w http.ResponseWriter, err error, snapshot CollaborationSnapshot) {
	kind := tools.CollaborativeShellErrorKind(err)
	status := http.StatusConflict
	if kind == "controller_unavailable" || kind == "unsupported_store" {
		status = http.StatusServiceUnavailable
	}
	if kind == "" {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			kind = "request_canceled"
		} else {
			kind = "shell_error"
			status = http.StatusInternalServerError
		}
	}
	wire.WriteJSON(w, status, map[string]any{
		"error":         map[string]any{"type": kind, "message": err.Error()},
		"collaboration": snapshot,
	})
}
