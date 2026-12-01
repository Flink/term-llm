package session

import (
	"context"

	"github.com/term-llm/term-llm/internal/session/modelevidence"
)

// WithModelSelectionRecording records engine observations while the caller owns the run.
func WithModelSelectionRecording(ctx context.Context, store Store, id string) context.Context {
	switch s := store.(type) {
	case *LoggingStore:
		return WithModelSelectionRecording(ctx, s.Store, id)
	case *SQLiteStore:
		if s != nil && !s.ReadOnly() && s.hasLastModelSelection && id != "" {
			var args []any
			if fence, ok := ResponseRunFenceFromContext(ctx); ok {
				args = []any{fence.ResponseID, fence.OwnerInstanceID, fence.FencingToken, responseRunOrphanGrace.Milliseconds()}
			}
			return modelevidence.RecordSelection(ctx, s.db, id, args)
		}
	}
	return ctx
}
