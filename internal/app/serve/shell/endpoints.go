package shell

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	servehttp "github.com/term-llm/term-llm/internal/serve/http"
)

// Endpoints owns HTTP shell manager lifetime, including permanent shutdown.
// Its zero value is ready for use; it must not be copied after first use.
type Endpoints struct {
	mu      sync.Mutex
	manager *Manager
	closed  bool
}

// Host supplies session/workspace identity and runtime collaboration authority.
// EnableShellCollaboration must invoke reply synchronously while its idle-runtime
// guard is still held. The caller holds the shell collaboration lock throughout.
type Host interface {
	ShellEnabled() bool
	ShellSessionExists(string) bool
	ShellCWD(context.Context, string) (string, error)
	ShellContext(context.Context) (context.Context, context.CancelFunc)
	ShellCollaborationSnapshot(context.Context, string, *Shell) CollaborationSnapshot
	EnableShellCollaboration(context.Context, string, *Shell, string, func(CollaborationSnapshot, error))
	ShellWorkspaceError(http.ResponseWriter, error)
}

type createRequest struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

type idRequest struct {
	ShellID string `json:"shell_id"`
}

type inputRequest struct {
	ShellID string `json:"shell_id"`
	Data    string `json:"data"`
}

type resizeRequest struct {
	ShellID string `json:"shell_id"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
}

type collaborationRequest struct {
	ShellID string `json:"shell_id"`
	Enabled bool   `json:"enabled"`
}

type interruptRequest struct {
	ShellID   string `json:"shell_id"`
	CommandID string `json:"command_id"`
}

func (s *Endpoints) Manager(exists func(string) bool) (*Manager, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if s.manager == nil {
		s.manager = NewManager(30*time.Minute, exists)
	}
	return s.manager, nil
}

func (s *Endpoints) CloseSession(sessionID string) {
	s.mu.Lock()
	manager := s.manager
	s.mu.Unlock()
	if manager != nil {
		manager.CloseSession(sessionID)
	}
}

func (s *Endpoints) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	manager := s.manager
	s.manager = nil
	s.mu.Unlock()
	if manager != nil {
		manager.Close()
	}
}

func SameOriginRequest(r *http.Request) bool {
	fetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if fetchSite == "cross-site" {
		return false
	}
	// Direct, Hub-proxied, and reverse-Hub requests all originate as a
	// same-origin browser fetch. Hub transports deliberately replace the backend
	// Host, so the browser-owned Fetch Metadata signal is authoritative there.
	if fetchSite == "same-origin" {
		return true
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}
	return origin == scheme+"://"+r.Host
}

func (s *Endpoints) Handle(host Host, w http.ResponseWriter, r *http.Request, sessionID, suffix string) {
	if !Supported() || !host.ShellEnabled() {
		wire.WriteOpenAIError(w, http.StatusNotImplemented, "unsupported_error", "interactive shells are unavailable")
		return
	}
	if !SameOriginRequest(r) {
		wire.WriteOpenAIError(w, http.StatusForbidden, "invalid_origin", "shell requests must come from the first-party UI origin")
		return
	}
	switch suffix {
	case "shell":
		if r.Method == http.MethodPost {
			s.handleShellCreate(host, w, r, sessionID)
			return
		}
		if r.Method == http.MethodDelete {
			s.handleShellDelete(host, w, r, sessionID)
			return
		}
		w.Header().Set("Allow", "POST, DELETE")
	case "shell/stream":
		if r.Method == http.MethodGet {
			s.handleShellStream(host, w, r, sessionID)
			return
		}
		w.Header().Set("Allow", "GET")
	case "shell/input":
		if r.Method == http.MethodPost {
			s.handleShellInput(host, w, r, sessionID)
			return
		}
		w.Header().Set("Allow", "POST")
	case "shell/resize":
		if r.Method == http.MethodPost {
			s.handleShellResize(host, w, r, sessionID)
			return
		}
		w.Header().Set("Allow", "POST")
	case "shell/collaboration":
		if r.Method == http.MethodPost {
			s.HandleCollaboration(host, w, r, sessionID)
			return
		}
		w.Header().Set("Allow", "POST")
	case "shell/interrupt":
		if r.Method == http.MethodPost {
			s.HandleInterrupt(host, w, r, sessionID)
			return
		}
		w.Header().Set("Allow", "POST")
	}
	wire.WriteOpenAIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed")
}

func decodeServeShellJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	if err := wire.RequireJSONContentType(r); err != nil {
		wire.WriteOpenAIError(w, http.StatusUnsupportedMediaType, "invalid_request_error", err.Error())
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, InputBytes*2)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid shell request")
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid shell request")
		return false
	}
	return true
}

func (s *Endpoints) handleShellCreate(host Host, w http.ResponseWriter, r *http.Request, sessionID string) {
	var req createRequest
	if !decodeServeShellJSON(w, r, &req) {
		return
	}
	if !ValidSize(req.Cols, req.Rows) {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid terminal size")
		return
	}
	cwd, err := host.ShellCWD(r.Context(), sessionID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
		} else {
			host.ShellWorkspaceError(w, err)
		}
		return
	}
	manager, err := s.Manager(host.ShellSessionExists)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	shell, created, err := manager.Create(sessionID, cwd, req.Cols, req.Rows)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	collaboration := host.ShellCollaborationSnapshot(r.Context(), sessionID, shell)
	wire.WriteJSON(w, status, map[string]any{
		"shell_id": shell.ID(), "cwd": shell.CWD(), "created": created, "state": "running",
		"collaboration": collaboration,
	})
}

func writeServeShellError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrClosed):
		wire.WriteOpenAIError(w, http.StatusServiceUnavailable, "shell_unavailable", "shell service is shutting down")
	case errors.Is(err, ErrStale):
		wire.WriteOpenAIError(w, http.StatusConflict, "stale_shell", "shell generation is stale")
	case errors.Is(err, ErrInputQueueFull):
		wire.WriteOpenAIError(w, http.StatusConflict, "shell_input_busy", err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		wire.WriteOpenAIError(w, http.StatusConflict, "shell_input_rejected", "shell input could not be delivered")
	case errors.Is(err, io.ErrClosedPipe):
		wire.WriteOpenAIError(w, http.StatusConflict, "shell_exited", "shell has exited")
	default:
		wire.WriteOpenAIError(w, http.StatusInternalServerError, "shell_error", err.Error())
	}
}

func (s *Endpoints) handleShellInput(host Host, w http.ResponseWriter, r *http.Request, sessionID string) {
	var req inputRequest
	if !decodeServeShellJSON(w, r, &req) {
		return
	}
	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil || len(data) == 0 || len(data) > InputBytes {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid shell input")
		return
	}
	manager, err := s.Manager(host.ShellSessionExists)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	shell, err := manager.Get(sessionID, strings.TrimSpace(req.ShellID))
	if err == nil {
		err = shell.WriteBrowserInput(r.Context(), data)
	}
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	wire.WriteJSON(w, http.StatusOK, map[string]any{"accepted": len(data)})
}

func (s *Endpoints) handleShellResize(host Host, w http.ResponseWriter, r *http.Request, sessionID string) {
	var req resizeRequest
	if !decodeServeShellJSON(w, r, &req) {
		return
	}
	if !ValidSize(req.Cols, req.Rows) {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid terminal size")
		return
	}
	manager, err := s.Manager(host.ShellSessionExists)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	shell, err := manager.Get(sessionID, strings.TrimSpace(req.ShellID))
	if err == nil {
		err = shell.Resize(req.Cols, req.Rows)
	}
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Endpoints) handleShellDelete(host Host, w http.ResponseWriter, r *http.Request, sessionID string) {
	var req idRequest
	if !decodeServeShellJSON(w, r, &req) {
		return
	}
	manager, err := s.Manager(host.ShellSessionExists)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	if err := manager.CloseShell(sessionID, strings.TrimSpace(req.ShellID)); err != nil {
		writeServeShellError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeShellSSE(w io.Writer, event string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	return err
}

func (s *Endpoints) handleShellStream(host Host, w http.ResponseWriter, r *http.Request, sessionID string) {
	shellID := strings.TrimSpace(r.URL.Query().Get("shell_id"))
	offset, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("offset")), 10, 64)
	if err != nil || offset < 0 || shellID == "" {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "shell_id and a non-negative offset are required")
		return
	}
	manager, err := s.Manager(host.ShellSessionExists)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	shell, err := manager.Get(sessionID, shellID)
	if err != nil {
		writeServeShellError(w, err)
		return
	}
	ctx, cancel := host.ShellContext(r.Context())
	defer cancel()
	stream := servehttp.NewStreamingResponseWriter(w, servehttp.StreamWriteTimeout)
	flusher, ok := stream.(http.Flusher)
	if !ok {
		wire.WriteOpenAIError(w, http.StatusInternalServerError, "server_error", "streaming is unsupported")
		return
	}
	wire.SetSSEHeaders(stream)
	stream.Header().Set("Cache-Control", "no-cache, no-transform")
	initial := shell.Snapshot(offset)
	collaboration := host.ShellCollaborationSnapshot(r.Context(), sessionID, shell)
	eventSequence := collaboration.Sequence
	if err := writeShellSSE(stream, "ready", map[string]any{
		"shell_id": shell.ID(), "cwd": shell.CWD(), "offset": offset,
		"base_offset": initial.BaseOffset, "next_offset": initial.NextOffset,
		"heartbeat_ms": Heartbeat.Milliseconds(), "replay_bytes": ReplayBytes,
		"sequence": eventSequence, "collaboration": collaboration,
	}); err != nil {
		return
	}
	flusher.Flush()
	heartbeat := time.NewTicker(Heartbeat)
	defer heartbeat.Stop()
	exitSent := false
	for {
		snapshot := shell.Snapshot(offset)
		events, overrun, _ := shell.CollaborationEventsAfter(eventSequence)
		if overrun {
			collaboration := host.ShellCollaborationSnapshot(r.Context(), sessionID, shell)
			if err := writeShellSSE(stream, "collaboration", collaboration); err != nil {
				return
			}
			eventSequence = collaboration.Sequence
			flusher.Flush()
			continue
		}
		if len(events) > 0 {
			for _, event := range events {
				if err := writeShellSSE(stream, event.Type, event); err != nil {
					return
				}
				eventSequence = event.Sequence
			}
			flusher.Flush()
			continue
		}
		if snapshot.Reset {
			if err := writeShellSSE(stream, "reset", map[string]any{"offset": snapshot.BaseOffset, "reason": "replay_window"}); err != nil {
				return
			}
			offset = snapshot.BaseOffset
			flusher.Flush()
			continue
		}
		if len(snapshot.Data) > 0 {
			next := snapshot.DataOffset + int64(len(snapshot.Data))
			if err := writeShellSSE(stream, "output", map[string]any{
				"offset": snapshot.DataOffset, "next_offset": next,
				"data": base64.StdEncoding.EncodeToString(snapshot.Data),
			}); err != nil {
				return
			}
			offset = next
			flusher.Flush()
			continue
		}
		if snapshot.Exited && !exitSent {
			finalCollaboration := host.ShellCollaborationSnapshot(r.Context(), sessionID, shell)
			if err := writeShellSSE(stream, "collaboration", finalCollaboration); err != nil {
				return
			}
			if err := writeShellSSE(stream, "exit", map[string]any{
				"shell_id": shell.ID(), "offset": snapshot.NextOffset, "exit_code": snapshot.ExitCode,
				"collaboration": finalCollaboration,
			}); err != nil {
				return
			}
			flusher.Flush()
			exitSent = true
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-snapshot.Changed:
		case <-heartbeat.C:
			if _, err := io.WriteString(stream, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// NewEndpoints adopts a preconfigured manager; the zero value instead creates
// one lazily. Adoption happens before serving requests or closing the component.
func NewEndpoints(manager *Manager) Endpoints { return Endpoints{manager: manager} }
