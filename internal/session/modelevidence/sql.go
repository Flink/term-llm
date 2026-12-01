package modelevidence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/runtimeoutput"
	"github.com/term-llm/term-llm/internal/sqliteutil"
)

// MigrateV78 adds an empty observation for existing sessions.
func MigrateV78(db sqliteutil.Executor) error {
	exists, err := sqliteutil.ColumnExists(db, "sessions", "last_model_selection")
	if err != nil {
		return fmt.Errorf("inspect sessions.last_model_selection: %w", err)
	}
	if !exists {
		if _, err := db.Exec(`ALTER TABLE sessions ADD COLUMN last_model_selection TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("add sessions.last_model_selection: %w", err)
		}
	}
	return nil
}

type SelectionScanner struct{ Dest **core.ModelSelection }

func (s SelectionScanner) Scan(src any) error {
	text, ok := src.(string)
	if !ok {
		return fmt.Errorf("invalid last model selection SQL type %T", src)
	}
	if text != "" {
		return json.Unmarshal([]byte(text), s.Dest)
	}
	return nil
}

// MetadataAssignments invalidates observations when their model identity changes.
func MetadataAssignments(provider, key, model string, total, count, window int, withEstimate, withSelection bool) (string, []any) {
	const modelChanged = "provider IS NOT ? OR COALESCE(provider_key, '') <> ? OR model IS NOT ?"
	args := []any{provider, key, model}
	clause := "last_context_window = CASE WHEN " + modelChanged + " THEN 0 ELSE last_context_window END"
	if withEstimate {
		clause = "last_total_tokens = ?, last_message_count = ?, last_context_window = ?"
		args = []any{max(0, total), max(0, count), max(0, window)}
	}
	if withSelection {
		clause += ", last_model_selection = CASE WHEN " + modelChanged + " THEN '' ELSE last_model_selection END"
		args = append(args, provider, key, model)
	}
	return clause, args
}

// RecordSelection captures successful main-model turns, not helper requests.
func RecordSelection(ctx context.Context, db *sql.DB, id string, fence []any) context.Context {
	return core.WithModelSelectionObserver(ctx, id, func(ctx context.Context, selection core.ModelSelection) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		if err := writeSelection(ctx, db, id, selection, fence); err != nil {
			runtimeoutput.Warn("record session model selection", "session_id", id, "error", err)
		}
	})
}

func writeSelection(ctx context.Context, db *sql.DB, id string, selection core.ModelSelection, fence []any) error {
	data, err := json.Marshal(selection)
	if err != nil {
		return fmt.Errorf("encode last model selection: %w", err)
	}
	raw := string(data)
	query := `UPDATE sessions SET last_model_selection = ? WHERE id = ? AND last_model_selection <> ?`
	args := []any{raw, id, raw}
	if len(fence) > 0 {
		query += ` AND EXISTS (SELECT 1 FROM serve_response_lifecycle
    WHERE session_id = sessions.id AND state = 'running'
    AND response_id = ? AND owner_instance_id = ? AND fencing_token = ?
    AND lease_expires_at + ? > CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER))`
		args = append(args, fence...)
	}
	_, err = db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("update last model selection: %w", err)
	}
	return nil
}

// MigrateContextWindowV70 adds the context-window estimate to sessions.
func MigrateContextWindowV70(db sqliteutil.Executor) error {
	exists, err := sqliteutil.ColumnExists(db, "sessions", "last_context_window")
	if err != nil {
		return fmt.Errorf("inspect sessions.last_context_window: %w", err)
	}
	if !exists {
		if _, err := db.Exec(`ALTER TABLE sessions ADD COLUMN last_context_window INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("add sessions.last_context_window: %w", err)
		}
	}
	return nil
}

func ContextEstimateColumns(hasTotal, hasCount, hasWindow bool) []string {
	var columns []string
	if hasTotal {
		columns = append(columns, "last_total_tokens")
	}
	if hasCount {
		columns = append(columns, "last_message_count")
	}
	if hasWindow {
		columns = append(columns, "last_context_window")
	}
	return columns
}

func SelectionColumn(hasSelection bool) string {
	if hasSelection {
		return "last_model_selection"
	}
	return "''"
}

func ContextWindowColumn(hasWindow bool) string {
	if hasWindow {
		return "last_context_window"
	}
	return "0 AS last_context_window"
}
