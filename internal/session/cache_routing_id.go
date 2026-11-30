package session

import (
	"context"

	"github.com/term-llm/term-llm/internal/session/cacherouting"
)

func (s *SQLiteStore) cacheRoutingIDColumn() string {
	if s.hasCacheRoutingID {
		return cacherouting.Column
	}
	return "'' AS " + cacherouting.Column
}

// cacheRoutingCompactionStore persists the cache routing ID atomically with
// the compaction boundary. Stores without this capability still compact.
type cacheRoutingCompactionStore interface {
	CompactMessagesWithCacheRoutingID(ctx context.Context, sessionID string, messages []Message, routingID string) error
}

func compactMessagesWithCacheRoutingID(ctx context.Context, store Store, sessionID string, messages []Message, routingID string) error {
	if routingStore, ok := store.(cacheRoutingCompactionStore); ok {
		return routingStore.CompactMessagesWithCacheRoutingID(ctx, sessionID, messages, routingID)
	}
	return store.CompactMessages(ctx, sessionID, messages)
}

// CompactMessagesWithCacheRoutingID forwards compaction and its cache routing ID to the wrapped store.
func (s *LoggingStore) CompactMessagesWithCacheRoutingID(ctx context.Context, sessionID string, messages []Message, routingID string) error {
	return compactMessagesWithCacheRoutingID(ctx, s.Store, sessionID, messages, routingID)
}
