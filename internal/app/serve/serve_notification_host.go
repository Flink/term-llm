package serve

import (
	"context"
	"net/http"

	"github.com/term-llm/term-llm/internal/app/serve/notification"
	"github.com/term-llm/term-llm/internal/session"
)

func (s *serveServer) NotificationStore() session.Store { return s.store }

func (s *serveServer) validateResolvedResponsesAdmission(w http.ResponseWriter, r *http.Request, ctx context.Context, draftID, sessionID string) bool {
	// Fence the resolved identity, not just the header. previous_response_id
	// reaches a session by a different key, and L0 made child transcripts — and
	// therefore their durable response IDs — ordinary things a client now holds.
	if delegated, delegatedErr := s.sessionIsDelegatedRun(ctx, sessionID); delegatedErr != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "server_error", "failed to look up session")
		return true
	} else if delegated {
		writeOpenAIError(w, http.StatusConflict, "conflict_error", delegatedSessionWriteMessage)
		return true
	}

	if draftID != "" {
		if err := s.promoteDraftMCPSelection(ctx, draftID, sessionID); err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "server_error", err.Error())
			return true
		}
	}

	if _, branchContextActive := s.branchNotes.Load(sessionID); branchContextActive {
		writeOpenAIError(w, http.StatusConflict, "conflict_error", "branch context is still being prepared")
		return true
	}

	return false
}

func (s *serveServer) ValidateCompletionPushTarget(ctx context.Context, id string) (string, error) {
	return s.validateCompletionPushTarget(ctx, id)
}
func (s *serveServer) NotificationPreviousResponse(ctx context.Context, previous string) (string, bool) {
	if id, ok := parseDurableResponseMessageID(previous); ok {
		if s.store == nil {
			return "", false
		}
		message, err := getMessageByID(ctx, s.store, id)
		if err != nil || message.ResponseID == "" {
			return "", false
		}
		return message.ResponseID, true
	}
	return previous, true
}

var _ notification.Host = (*serveServer)(nil)
