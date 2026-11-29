package notification

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/session"
)

func (s *Endpoints) RetireTurn(host Host, ctx context.Context, responseID string) bool {
	store, ok := session.AsNotificationTurnStore(host.NotificationStore())
	if !ok {
		return true
	}
	if err := store.CancelNotificationTurn(ctx, responseID); err != nil && !errors.Is(err, session.ErrNotFound) {
		log.Printf("warning: cancel logical notification turn: %v", err)
		return false
	}
	return true
}

func (s *Endpoints) CancelTurn(host Host, w http.ResponseWriter, r *http.Request, responseID string) bool {
	store, ok := session.AsNotificationTurnStore(host.NotificationStore())
	if !ok {
		return false
	}
	err := store.CancelNotificationTurn(r.Context(), responseID)
	if errors.Is(err, session.ErrNotFound) {
		return false
	}
	if err != nil {
		wire.WriteOpenAIError(w, 500, "server_error", "failed to cancel notification turn")
		return true
	}
	wire.WriteJSON(w, http.StatusOK, map[string]any{"id": responseID, "object": "response.cancel", "status": "cancelled"})
	return true
}
