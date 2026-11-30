package cacherouting

import (
	"fmt"

	"github.com/term-llm/term-llm/internal/sqliteutil"
)

// Column is the sessions column holding core.Request.CacheRoutingID. Empty
// means the session's own ID.
const Column = "cache_routing_id"

// legacyColumn is the name a pre-release v74 used. It suggested the Responses
// request-body prompt_cache_key, which this value is not.
const legacyColumn = "prompt_cache_key"

// InheritSQL copies the source's effective routing ID to a fork without
// changing the fork's own conversation identity. Arguments: source ID, child ID.
const InheritSQL = `
UPDATE sessions
SET cache_routing_id = (SELECT COALESCE(NULLIF(cache_routing_id, ''), id) FROM sessions WHERE id = ?)
WHERE id = ?`

// MigrateV74 adds the routing ID column.
func MigrateV74(db sqliteutil.Executor) error {
	exists, err := sqliteutil.ColumnExists(db, "sessions", Column)
	if err != nil {
		return fmt.Errorf("inspect sessions.%s: %w", Column, err)
	}
	if exists {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE sessions ADD COLUMN ` + Column + ` TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("add sessions.%s: %w", Column, err)
	}
	return nil
}

// MigrateV75 renames the column a pre-release v74 created as prompt_cache_key,
// keeping its values. Databases without that column are unchanged.
func MigrateV75(db sqliteutil.Executor) error {
	legacy, err := sqliteutil.ColumnExists(db, "sessions", legacyColumn)
	if err != nil {
		return fmt.Errorf("inspect sessions.%s: %w", legacyColumn, err)
	}
	if !legacy {
		return nil
	}
	current, err := sqliteutil.ColumnExists(db, "sessions", Column)
	if err != nil {
		return fmt.Errorf("inspect sessions.%s: %w", Column, err)
	}
	if current {
		return fmt.Errorf("sessions has both %s and %s", legacyColumn, Column)
	}
	if _, err := db.Exec(`ALTER TABLE sessions RENAME COLUMN ` + legacyColumn + ` TO ` + Column); err != nil {
		return fmt.Errorf("rename sessions.%s: %w", legacyColumn, err)
	}
	return nil
}
