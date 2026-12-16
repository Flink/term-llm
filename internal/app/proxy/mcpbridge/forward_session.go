package mcpbridge

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"
)

const (
	forwardDefaultMaxSessionsGlobal    = 1024
	forwardDefaultMaxSessionsPerCaller = 64
	forwardDefaultSessionIdleTTL       = 30 * time.Minute
)

var (
	errForwardSessionCanceled  = errors.New("request canceled")
	errForwardSessionCollision = errors.New("upstream session collision across bindings")
	errForwardSessionLimit     = errors.New("session capacity reached")
)

type forwardUpstreamSessionKey struct {
	resource   string
	upstreamID string
}

type forwardSessionEntry struct {
	handle     string
	resource   string
	upstreamID string
	binding    Binding
	lastUsed   time.Time
}

func (f *Forwarder) clock() time.Time {
	if f.now != nil {
		return f.now()
	}
	return time.Now()
}

func (f *Forwarder) isExpiredLocked(e *forwardSessionEntry, now time.Time) bool {
	return f.sessionIdleTTL > 0 && now.Sub(e.lastUsed) > f.sessionIdleTTL
}

func (f *Forwarder) deleteSessionLocked(e *forwardSessionEntry) {
	delete(f.sessions, e.handle)
	key := forwardUpstreamSessionKey{resource: e.resource, upstreamID: e.upstreamID}
	if cur, ok := f.byUpstream[key]; ok && cur == e.handle {
		delete(f.byUpstream, key)
	}
	if n := f.callerSessions[e.binding.Caller]; n <= 1 {
		delete(f.callerSessions, e.binding.Caller)
	} else {
		f.callerSessions[e.binding.Caller] = n - 1
	}
}

func (f *Forwarder) pruneExpiredLocked(now time.Time) {
	for _, e := range f.sessions {
		if f.isExpiredLocked(e, now) {
			f.deleteSessionLocked(e)
		}
	}
}

func (f *Forwarder) lookupSession(handle string, b Binding) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[handle]
	if !ok {
		return "", false
	}
	now := f.clock()
	if f.isExpiredLocked(e, now) {
		f.deleteSessionLocked(e)
		return "", false
	}
	if e.binding != b {
		return "", false
	}
	e.lastUsed = now
	return e.upstreamID, true
}

func (f *Forwarder) hasSession(handle string, b Binding) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[handle]
	if !ok {
		return false
	}
	now := f.clock()
	if f.isExpiredLocked(e, now) {
		f.deleteSessionLocked(e)
		return false
	}
	return e.binding == b
}

func (f *Forwarder) touchSession(handle string, b Binding) {
	if handle == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.sessions[handle]; ok && e.binding == b {
		now := f.clock()
		if f.isExpiredLocked(e, now) {
			f.deleteSessionLocked(e)
			return
		}
		e.lastUsed = now
	}
}

func (f *Forwarder) retireSession(handle string, b Binding) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[handle]
	if !ok {
		return "", false
	}
	now := f.clock()
	if f.isExpiredLocked(e, now) {
		f.deleteSessionLocked(e)
		return "", false
	}
	if e.binding != b {
		return "", false
	}
	upstreamID := e.upstreamID
	f.deleteSessionLocked(e)
	return upstreamID, true
}

func (f *Forwarder) retireSessionIfMatches(handle string, b Binding, upstreamID string) {
	if handle == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.sessions[handle]; ok && e.binding == b && e.upstreamID == upstreamID {
		f.deleteSessionLocked(e)
	}
}

func (f *Forwarder) mapUpstreamSession(activeID uint64, b Binding, resource, upstreamID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	act, ok := f.active[activeID]
	if !ok || act.canceled {
		return "", errForwardSessionCanceled
	}

	now := f.clock()
	key := forwardUpstreamSessionKey{resource: resource, upstreamID: upstreamID}
	if existingHandle, exists := f.byUpstream[key]; exists {
		if existing, ok := f.sessions[existingHandle]; ok {
			if f.isExpiredLocked(existing, now) {
				f.deleteSessionLocked(existing)
			} else if existing.binding != b {
				return "", errForwardSessionCollision
			} else {
				existing.lastUsed = now
				return existing.handle, nil
			}
		} else {
			delete(f.byUpstream, key)
		}
	}

	if len(f.sessions) >= f.maxSessionsGlobal || f.callerSessions[b.Caller] >= f.maxSessionsPerCaller {
		f.pruneExpiredLocked(now)
	}
	if len(f.sessions) >= f.maxSessionsGlobal || f.callerSessions[b.Caller] >= f.maxSessionsPerCaller {
		return "", errForwardSessionLimit
	}

	handle, err := f.newHandleLocked(upstreamID)
	if err != nil {
		return "", err
	}
	entry := &forwardSessionEntry{
		handle:     handle,
		resource:   resource,
		upstreamID: upstreamID,
		binding:    b,
		lastUsed:   now,
	}
	f.sessions[handle] = entry
	f.byUpstream[key] = handle
	f.callerSessions[b.Caller]++
	return handle, nil
}

func (f *Forwarder) newHandleLocked(upstreamID string) (string, error) {
	var raw [32]byte
	for i := 0; i < 8; i++ {
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		h := base64.RawURLEncoding.EncodeToString(raw[:])
		if h == upstreamID {
			continue
		}
		if _, exists := f.sessions[h]; !exists {
			return h, nil
		}
	}
	return "", errors.New("could not allocate unique session handle")
}

func (f *Forwarder) cancelSessionsLocked(server, caller string) {
	for _, e := range f.sessions {
		if forwardMatchesScope(e.binding, server, caller) {
			f.deleteSessionLocked(e)
		}
	}
}

func forwardMatchesScope(b Binding, server, caller string) bool {
	if server != "" && b.Server != server {
		return false
	}
	if caller != "" && b.Caller != caller {
		return false
	}
	return true
}
