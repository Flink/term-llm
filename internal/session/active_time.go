package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/term-llm/term-llm/internal/session/activetimedb"
)

type ResponseRunActiveCheckpoint = activetimedb.Checkpoint

// ResponseRunTimingStore is optional, even on a store that supports lifecycle
// fencing. A timed renewal returns the winning durable checkpoint, if any.
type ResponseRunTimingStore interface {
	RenewTimedResponseRunLease(context.Context, string, string, int64, *ResponseRunActiveCheckpoint) (ResponseRunLease, error)
}

func AsResponseRunTimingStore(store Store) (ResponseRunTimingStore, bool) {
	if logging, ok := store.(*LoggingStore); ok {
		timing, supported := AsResponseRunTimingStore(logging.Store)
		if !supported {
			return nil, false
		}
		return &loggingResponseRunTimingStore{logger: logging, store: timing}, true
	}
	if sqlite, ok := store.(*SQLiteStore); ok && sqlite.cfg.ReadOnly {
		return nil, false
	}
	timing, ok := store.(ResponseRunTimingStore)
	return timing, ok
}

func (s *SQLiteStore) activeTimeColumns(prefix string) string {
	if !s.hasActiveTime {
		return "0, 0, NULL, 0, 0, 0, 0"
	}
	return activetimedb.SessionTimingColumns(prefix, s.hasTurnActiveFence)
}

func (s *SQLiteStore) RenewResponseRunLease(ctx context.Context, responseID, ownerInstanceID string, fencingToken int64) (ResponseRunLease, error) {
	return s.RenewTimedResponseRunLease(ctx, responseID, ownerInstanceID, fencingToken, nil)
}

func (s *SQLiteStore) RenewTimedResponseRunLease(ctx context.Context, responseID, ownerInstanceID string, fencingToken int64, timing *ResponseRunActiveCheckpoint) (ResponseRunLease, error) {
	expires, active, err := activetimedb.Renew(ctx, s.db, responseID, ownerInstanceID, fencingToken, defaultResponseRunLease, responseRunOrphanGrace, timing)
	if err != nil {
		return ResponseRunLease{}, responseLeaseError("renew response run lease", err)
	}
	return ResponseRunLease{ResponseID: responseID, FencingToken: fencingToken, LeaseExpiresAt: expires, Active: active}, nil
}

type loggingResponseRunTimingStore struct {
	logger *LoggingStore
	store  ResponseRunTimingStore
}

func (s *loggingResponseRunTimingStore) RenewTimedResponseRunLease(ctx context.Context, id, owner string, fence int64, timing *ResponseRunActiveCheckpoint) (ResponseRunLease, error) {
	lease, err := s.store.RenewTimedResponseRunLease(ctx, id, owner, fence, timing)
	if err != nil && !errors.Is(err, ErrResponseRunLeaseLost) {
		s.logger.logOnce("RenewTimedResponseRunLease", err)
	}
	return lease, err
}

func responseLeaseError(operation string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrResponseRunLeaseLost
	}
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return nil
}
