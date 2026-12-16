package mcpbridge

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// A caller's cancellation or revocation must not discard a rotated grant that
// other callers depend on. The network operation is owned by the controller,
// bounded separately and drained at shutdown. No SQLite lock spans the call.
func (c *Controller) acquire(ctx context.Context, b Binding, force bool) (Target, error) {
	for {
		if err := ctx.Err(); err != nil {
			return Target{}, err
		}
		c.Mu.RLock()
		target, wait, err := c.acquireLocked(ctx, b, force, false)
		c.Mu.RUnlock()
		if err == errNeedsRefresh {
			// Recheck everything after upgrading. Ordinary calls never take the
			// global writer lock, and token plaintext isn't cached between calls.
			c.Mu.Lock()
			target, wait, err = c.acquireLocked(ctx, b, force, true)
			c.Mu.Unlock()
		}
		if err != nil || wait == nil {
			return target, err
		}
		select {
		case <-ctx.Done():
			return Target{}, ctx.Err()
		case <-wait:
		}
		force = false
	}
}

var errNeedsRefresh = errors.New("refresh needs write lock")

func (c *Controller) acquireLocked(ctx context.Context, b Binding, force, writable bool) (Target, <-chan struct{}, error) {
	v, err := c.load(b.Server)
	if err != nil || c.ctx.Err() != nil || v.Origin != c.Origin || v.registration != b.Registration || v.Epoch != b.Epoch || v.Epoch == "" {
		return Target{}, nil, unavailable
	}
	if v.Status != "connected" && !(force && v.Status == "repair") {
		return Target{}, nil, unavailable
	}
	if b.Caller != "" && (!v.ready(c.Origin) || !c.bound(v, b)) {
		return Target{}, nil, unavailable
	}
	if v.Refreshing {
		if done := c.flights[v.Epoch]; done != nil {
			return Target{}, done, nil
		}
		return Target{}, nil, unavailable
	}
	t, err := c.token(v)
	if err != nil {
		return Target{}, nil, err
	}
	if !force && !v.Rejected && time.Until(t.Expiry) > 10*time.Second {
		return Target{Binding: b, Resource: v.Resource, AccessToken: t.AccessToken, Revision: v.Revision}, nil, nil
	}
	if time.Now().Unix() < v.RetryAfter || force && time.Now().Unix() < v.LastRefresh+15 {
		return Target{}, nil, unavailable
	}
	if !writable {
		return Target{}, nil, errNeedsRefresh
	}
	creds, err := c.credentials(v)
	if err != nil {
		return Target{}, nil, err
	}
	v.Refreshing = true
	if err := c.Write(ctx, func(tx *sql.Tx) error { return save(tx, v, false) }); err != nil {
		return Target{}, nil, err
	}
	done := make(chan struct{})
	c.flights[v.Epoch] = done
	c.wg.Add(1)
	go c.refresh(v, t, creds, done)
	return Target{}, done, nil
}
func scopesChanged(requested, previous, next string) bool {
	// If scope was omitted on the initial grant, RFC 6749 §5.1 implies the
	// requested scope. A first explicit report alone is not scope drift.
	if previous == "" {
		previous = requested
	}
	if next == "" || previous == "" {
		return false
	}
	x, y := strings.Fields(previous), strings.Fields(next)
	slices.Sort(x)
	slices.Sort(y)
	return !slices.Equal(x, y)
}
func (c *Controller) refresh(before server, previous Token, creds Credentials, done chan struct{}) {
	defer c.wg.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	next, err := Refresh(ctx, c.Client, before.Metadata, creds, previous)
	c.Mu.Lock()
	defer c.Mu.Unlock()
	defer close(done)
	defer delete(c.flights, before.Epoch)
	v, loadErr := c.load(before.id)
	if loadErr != nil || !v.Refreshing || v.registration != before.registration || v.Epoch != before.Epoch || v.Revision != before.Revision || v.Generation != before.Generation {
		return
	}
	prior := v.Status
	v.Refreshing = false
	switch {
	case prior == "blocked": // An interactive metadata check invalidated the authority.
	case errors.Is(err, errTokenNotSent):
		// Retry on demand after a cooldown, never in an unbounded loop.
		v.RetryAfter = time.Now().Add(15 * time.Second).Unix()
	case errors.Is(err, ErrInvalidClient):
		v.Status = "repair"
	case err != nil || scopesChanged(v.Scope, previous.Scope, next.Scope) || time.Until(next.Expiry) <= 10*time.Second:
		// Never submit a possibly consumed token twice, including ambiguous failures.
		v.Status = "reconnect"
	default:
		if err := c.setToken(&v, next); err != nil {
			c.forward.Cancel(v.id, "")
			return
		}
		v.LastRefresh = time.Now().Unix()
	}
	if err := c.Write(context.Background(), func(tx *sql.Tx) error { return save(tx, v, prior != v.Status) }); err != nil {
		// The persisted fence remains in force. Expose the same state as crash recovery.
		c.forward.Cancel(v.id, "")
		return
	}
	if v.Status != "connected" {
		c.forward.Cancel(v.id, "")
	}
}
func (c *Controller) reject(t Target) {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	v, err := c.load(t.Binding.Server)
	if err != nil || v.registration != t.Binding.Registration || v.Epoch != t.Binding.Epoch || v.Revision != t.Revision || v.Rejected {
		return
	}
	v.Rejected = true
	// Don't turn persistent audience/permission failures into a tight loop of
	// rotating grants. A rejected fresh token needs explicit intervention.
	repeated := v.Status == "connected" && time.Now().Unix() < v.LastRefresh+30
	if repeated {
		v.Status = "reconnect"
	}
	if err := c.Write(context.Background(), func(tx *sql.Tx) error { return save(tx, v, repeated) }); err != nil || repeated {
		c.forward.Cancel(v.id, "")
	}
}
func (c *Controller) check(ctx context.Context, action string, in input) (any, error) {
	c.Mu.RLock()
	v, err := c.current(in)
	c.Mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if v.Origin != c.Origin || v.Epoch == "" || action == "test" && !v.ready(c.Origin) {
		return nil, unavailable
	}
	b := Binding{Server: v.id, Registration: v.registration, Epoch: v.Epoch}
	target, err := c.acquire(ctx, b, action == "refresh")
	if err != nil {
		return nil, unavailable
	}
	if action == "refresh" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := Probe(ctx, c.Client, target.Resource, target.AccessToken)
	if errors.Is(err, errProbeUnauthorized) {
		c.reject(target)
	}
	if err != nil {
		return nil, problem{502, err.Error()}
	}
	c.Mu.RLock()
	defer c.Mu.RUnlock()
	if _, err := c.current(in); err != nil {
		return nil, err
	}
	return result, nil
}
