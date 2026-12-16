package mcpbridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/term-llm/term-llm/internal/filelock"
)

// Lease protects one proxy state directory for the lifetime of a writer.
// Neither lock file may be removed or replaced while writers are running.
type Lease struct {
	mu        sync.Mutex
	path      string
	release   func() error
	exclusive bool
	broken    error
}

// OpenLease joins the shared writers in an existing private directory before
// opening the DB. Even a shared lease prevents another writer adding MCP state.
func OpenLease(dir string) (*Lease, error) {
	path, err := filepath.Abs(filepath.Join(dir, "proxy.db.lease"))
	if err != nil {
		return nil, err
	}
	gate, err := lockGate(path)
	if err != nil {
		return nil, err
	}
	release, err := filelock.TryLockShared(path)
	if err = errors.Join(err, gate()); err != nil {
		if release != nil {
			err = errors.Join(err, release())
		}
		return nil, fmt.Errorf("acquire shared proxy lease: %w", err)
	}
	return &Lease{path: path, release: release}, nil
}

func lockGate(path string) (func() error, error) {
	gate, err := filelock.Lock(path + ".gate")
	if err != nil {
		return nil, fmt.Errorf("acquire proxy lease gate: %w", err)
	}
	return gate, nil
}

// Exclusive requires sole ownership before committing the first MCP draft.
// On success ownership is retained until Close, even after deleting all drafts.
func (l *Lease) Exclusive() error {
	return l.Startup(func() (bool, error) { return true, nil })
}

// Startup checks for MCP state under the gate and requires sole ownership if
// present. The check must be short and must not call back into the lease.
func (l *Lease) Startup(check func() (bool, error)) (err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.release == nil {
		return os.ErrClosed
	}
	if l.broken != nil {
		return l.broken
	}
	if l.exclusive {
		return nil
	}
	gate, err := lockGate(l.path)
	if err != nil {
		return err
	}
	defer func() {
		if l.release == nil {
			// Restoration failed. Keep the gate itself until shutdown: another
			// process must never gain ownership while this writer is still live.
			l.release = gate
			l.broken = err
		} else {
			err = errors.Join(err, gate())
		}
	}()
	needed, err := check()
	if err != nil || !needed {
		return err
	}

	// flock conversion isn't atomic and Windows requires unlocking first.
	// No new shared holder or competing upgrade can enter this gap.
	err = l.release()
	l.release = nil
	if err == nil {
		l.release, err = filelock.TryLock(l.path)
		if err == nil {
			l.exclusive = true
			return nil
		}
	}
	var restoreErr error
	l.release, restoreErr = filelock.TryLockShared(l.path)
	return fmt.Errorf("MCP requires exclusive proxy ownership: %w", errors.Join(err, restoreErr))
}

// Close releases ownership after all DB work and shutdown are complete.
func (l *Lease) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.release == nil {
		return nil
	}
	release := l.release
	l.release = nil
	return release()
}
