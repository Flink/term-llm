package mcp

import (
	"context"
	"errors"
	"sync"
)

// NewLazyManager defers reading the host's catalogue until the first Ensure.
// The loader preserves the invocation's strict overlay and proxy selection.
func NewLazyManager(load func(*Manager) error, options ...ManagerOption) *Manager {
	m := NewUnloadedManager(options...)
	var mu sync.Mutex
	m.initialConfig = func() error {
		mu.Lock()
		defer mu.Unlock()
		m.mu.RLock()
		loaded := m.config != nil
		m.mu.RUnlock()
		if loaded {
			return nil
		}
		return load(m)
	}
	return m
}

// EnsureConfig loads a lazy manager once and leaves an existing host snapshot intact.
func (m *Manager) EnsureConfig() error {
	if m.initialConfig != nil {
		return m.initialConfig()
	}
	return nil
}

// Ensure starts all requested servers before waiting for any one of them.
// Wait for the planner to install its wrappers even when joining a concurrent
// startup. Return only safe diagnostics: transport errors may contain secrets.
func (m *Manager) Ensure(ctx context.Context, names []string) map[string]string {
	failures := make(map[string]string)
	if len(names) == 0 {
		return failures
	}
	if m.EnsureConfig() != nil {
		for _, name := range names {
			failures[name] = "configuration unavailable"
		}
		return failures
	}
	pending := make(map[string]*ServerState)
	for _, name := range names {
		if ctx.Err() != nil {
			failures[name] = "cancelled"
			continue
		}
		if err := m.Enable(ctx, name); err != nil {
			var denied *PermissionError
			m.mu.RLock()
			_, configured := m.configServer(name)
			m.mu.RUnlock()
			switch {
			case errors.As(err, &denied):
				failures[name] = "access denied"
			case !configured:
				failures[name] = "not configured"
			default:
				failures[name] = "could not start"
			}
			continue
		}
		m.mu.RLock()
		pending[name] = m.statuses[name]
		m.mu.RUnlock()
	}
	for name, state := range pending {
		if state != nil && state.startupDone != nil {
			select {
			case <-state.startupDone:
			case <-ctx.Done():
				failures[name] = "cancelled"
				continue
			}
		}
		status, _ := m.ServerStatus(name)
		switch status {
		case StatusReady:
		case StatusAuthRequired:
			failures[name] = "authentication required"
		default:
			failures[name] = "connection failed"
		}
	}
	return failures
}
