package session

import (
	"context"
	"fmt"

	"github.com/term-llm/term-llm/internal/session/branchtree"
	"github.com/term-llm/term-llm/internal/session/cacherouting"
)

func (s *SQLiteStore) contextEstimateColumns() []string {
	var columns []string
	if s.hasLastTotalTokens {
		columns = append(columns, "last_total_tokens")
	}
	if s.hasLastMessageCount {
		columns = append(columns, "last_message_count")
	}
	if s.hasLastContextWindow {
		columns = append(columns, "last_context_window")
	}
	return columns
}

func (s *SQLiteStore) finalizeBranchTranscript(ctx context.Context, q sqliteQueryExecer, sourceID, childID string, anchorSequence, parentCompactionSeq int, preserveCompactionTail bool) error {
	// A fork before the latest boundary starts from a different context generation.
	if s.hasCacheRoutingID && (parentCompactionSeq < 0 || preserveCompactionTail) {
		if _, err := q.ExecContext(ctx, cacherouting.InheritSQL, sourceID, childID); err != nil {
			return fmt.Errorf("inherit branch cache routing ID: %w", err)
		}
	}
	if err := s.recomputeTranscriptMetadata(ctx, q, childID, true); err != nil {
		return err
	}
	if anchorSequence < 0 || !s.hasLastTotalTokens {
		return nil
	}

	nonTail := ""
	if s.hasMessageCompactionTail {
		nonTail = " AND COALESCE(compaction_tail, FALSE) = FALSE"
	}

	// Usage is written separately from messages, so this is an approximate
	// checkpoint. Only a tip fork can reuse the parent's reading through the
	// last assistant; an earlier fork can omit context already counted, including
	// a newer compaction summary. The engine estimates any suffix (e.g. path notes).
	_, err := q.ExecContext(ctx, branchtree.InheritContextEstimateSQL(s.contextEstimateColumns(), nonTail), childID, sourceID, anchorSequence)
	if err != nil {
		return fmt.Errorf("inherit branch context estimate: %w", err)
	}
	return nil
}
