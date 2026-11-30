package branchtree

import (
	"fmt"
	"strings"
)

// The v45 schema is shared by fresh databases and the historical migration.
const BranchSchemaV45SQL = `CREATE TABLE IF NOT EXISTS session_branches (
    child_session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    parent_session_id TEXT NOT NULL,
    fork_after_message_id INTEGER,
    fork_after_sequence INTEGER NOT NULL,
    idempotency_key TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_session_branches_idempotency
    ON session_branches(parent_session_id, idempotency_key)
    WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_session_branches_parent
    ON session_branches(parent_session_id);`

// ResolveAnchorSQL finds a fork's source message.
const ResolveAnchorSQL = `
SELECT sequence, role, text_content, COALESCE(compaction_tail, FALSE)
FROM messages WHERE id = ? AND session_id = ?`

// InsertSessionSQL creates a child with the source session's runtime settings.
const InsertSessionSQL = `
INSERT INTO sessions (
	id, number, name, summary, generated_short_title, generated_long_title,
	title_source, title_generated_at, title_basis_msg_seq, title_skipped_at,
	provider, provider_key, model, reasoning_effort, reasoning_mode, mode,
	approval_mode, origin, agent, cwd, worktree_dir, created_at, updated_at,
	archived, pinned, parent_id, search, tools, mcp, user_turns, llm_turns,
	tool_calls, input_tokens, cached_input_tokens, cache_write_tokens,
	output_tokens, last_total_tokens, last_message_count, status, tags,
	goal, share, compaction_seq, compaction_count, transcript_rev
)
SELECT ?, (SELECT COALESCE(MAX(number), 0) + 1 FROM sessions), '', '', '', '',
       '', NULL, 0, NULL,
       provider, provider_key, model, reasoning_effort, reasoning_mode, mode,
       approval_mode, origin, agent, cwd, worktree_dir, ?, ?,
       FALSE, FALSE, NULL, search, tools, mcp, 0, 0,
       0, 0, 0, 0, 0,
       0, 0, 'active', NULL,
       NULL, NULL, ?, ?, 0
FROM sessions WHERE id = ?`

// InsertProjectSessionSQL also copies the source project binding.
const InsertProjectSessionSQL = `
INSERT INTO sessions (
	id, number, name, summary, generated_short_title, generated_long_title,
	title_source, title_generated_at, title_basis_msg_seq, title_skipped_at,
	provider, provider_key, model, reasoning_effort, reasoning_mode, mode,
	approval_mode, origin, agent, cwd, worktree_dir, project_id, created_at, updated_at,
	archived, pinned, parent_id, search, tools, mcp, user_turns, llm_turns,
	tool_calls, input_tokens, cached_input_tokens, cache_write_tokens,
	output_tokens, last_total_tokens, last_message_count, status, tags,
	goal, share, compaction_seq, compaction_count, transcript_rev
)
SELECT ?, (SELECT COALESCE(MAX(number), 0) + 1 FROM sessions), '', '', '', '',
       '', NULL, 0, NULL,
       provider, provider_key, model, reasoning_effort, reasoning_mode, mode,
       approval_mode, origin, agent, cwd, worktree_dir, project_id, ?, ?,
       FALSE, FALSE, NULL, search, tools, mcp, 0, 0,
       0, 0, 0, 0, 0,
       0, 0, 'active', NULL,
       NULL, NULL, ?, ?, 0
FROM sessions WHERE id = ?`

// ConnectedTreeSQL selects the surviving conversation component for a session ID.
const ConnectedTreeSQL = `
WITH RECURSIVE component(id) AS (
	VALUES (?)
	UNION
	SELECT b.parent_session_id
	FROM session_branches b JOIN component c ON b.child_session_id = c.id
	JOIN sessions parent ON parent.id = b.parent_session_id
	UNION
	SELECT b.child_session_id
	FROM session_branches b JOIN component c ON b.parent_session_id = c.id
	JOIN sessions child ON child.id = b.child_session_id
)
SELECT sess.id, COALESCE(sess.number, 0), COALESCE(edge.parent_session_id, ''),
       COALESCE(edge.fork_after_message_id, 0), COALESCE(edge.fork_after_sequence, -1),
       COALESCE((SELECT copied.id FROM messages copied
                 WHERE copied.session_id = sess.id AND copied.sequence <= edge.fork_after_sequence
                   AND copied.role IN ('user', 'assistant')
                 ORDER BY copied.sequence DESC, copied.id DESC LIMIT 1), 0),
       COALESCE(NULLIF(sess.name, ''), NULLIF(sess.generated_short_title, ''), NULLIF(sess.summary, ''), 'Untitled'),
       COALESCE(anchor.role, ''), COALESCE(anchor.text_content, ''), sess.created_at
FROM component c
JOIN sessions sess ON sess.id = c.id
LEFT JOIN session_branches edge ON edge.child_session_id = sess.id
LEFT JOIN messages anchor ON anchor.id = edge.fork_after_message_id
ORDER BY sess.created_at, sess.number`

// CopyWorkspaceGrantsSQL carries the source's primary confirmation and durable
// additional capabilities as runtime settings. Legacy yolo rows are never
// authority and must not be copied into a child scope.
const CopyWorkspaceGrantsSQL = `
INSERT INTO session_workspace_grants (
	session_id, id, path, access, provenance, rationale, created_at, updated_at
)
SELECT ?, id, path, access, provenance, rationale, created_at, updated_at
FROM session_workspace_grants
WHERE session_id = ? AND LOWER(TRIM(provenance)) <> 'yolo'`

// CopyMessagesSQL copies through the fork point, excluding response and client IDs.
func CopyMessagesSQL(preserveCompactionTail bool, trimmedTextSQL, compactionSummaryPrefix string) string {
	compactionTailExpr, prefixFilter := "FALSE", ""
	if preserveCompactionTail {
		compactionTailExpr = "compaction_tail"
	} else {
		// An uncompacted fork only gets the visible prefix, not compaction artifacts.
		prefixFilter = fmt.Sprintf(`
			AND COALESCE(compaction_tail, FALSE) = FALSE
			AND NOT (role = 'user' AND substr(%s, 1, %d) = '%s')`,
			trimmedTextSQL, len(compactionSummaryPrefix), compactionSummaryPrefix)
	}
	return `
INSERT INTO messages (
	session_id, role, parts, text_content, duration_ms, turn_index,
	created_at, sequence, compaction_tail, author_id, client_message_id, response_id,
	assistant_segment_ordinal, segment_start_sequence, segment_end_sequence
)
SELECT ?, role, parts, text_content, duration_ms, turn_index,
       created_at, sequence, ` + compactionTailExpr + `, author_id, '', '', -1, 0, 0
FROM messages
WHERE session_id = ? AND sequence <= ?` + prefixFilter + `
ORDER BY sequence, id`
}

// InsertPathNoteSQL inserts a provider-context note without response ownership.
const InsertPathNoteSQL = `
INSERT INTO messages (
	session_id, role, parts, text_content, duration_ms, turn_index,
	created_at, sequence, compaction_tail, author_id, client_message_id, response_id,
	assistant_segment_ordinal, segment_start_sequence, segment_end_sequence
) VALUES (?, ?, ?, ?, 0, 0, ?, ?, FALSE, '', '', '', -1, 0, 0)`

// InsertEdgeSQL records the durable branch and idempotency edge.
const InsertEdgeSQL = `
INSERT INTO session_branches (
	child_session_id, parent_session_id, fork_after_message_id,
	fork_after_sequence, idempotency_key, created_at
) VALUES (?, ?, ?, ?, ?, ?)`

// LookupBranchSQL finds the child and its source anchor by idempotency key.
const LookupBranchSQL = `
SELECT child_session_id, fork_after_message_id, fork_after_sequence FROM session_branches
WHERE parent_session_id = ? AND idempotency_key = ?`

// CopiedAnchorSQL finds the last visible conversational row through the copied sequence.
const CopiedAnchorSQL = `SELECT id FROM messages WHERE session_id = ? AND sequence <= ? AND role IN ('user', 'assistant') ORDER BY sequence DESC, id DESC LIMIT 1`

// InheritContextEstimateSQL copies a context checkpoint only at the conversational tip.
func InheritContextEstimateSQL(columns []string, nonTail string) string {
	var set []string
	for _, column := range columns {
		set = append(set, column+" = COALESCE(parent."+column+", 0)")
	}
	return `
UPDATE sessions AS child SET ` + strings.Join(set, ", ") + `
FROM sessions AS parent
WHERE child.id = ? AND parent.id = ? AND parent.last_total_tokens > 0
AND NOT EXISTS (
	SELECT 1 FROM messages WHERE session_id = parent.id AND sequence > ?
	AND role IN ('user', 'assistant', 'tool')` + nonTail + `
)
AND EXISTS (
	SELECT 1 FROM messages WHERE session_id = child.id AND role = 'assistant'
	AND (child.compaction_seq < 0 OR sequence >= child.compaction_seq)
)`
}
