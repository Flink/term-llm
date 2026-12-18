package mcp

import (
	"context"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestEnsureStartsTogetherAndWaitsForCatalogueDelivery(t *testing.T) {
	server := ServerConfig{Command: os.Args[0], Env: map[string]string{runMCPManagerTestServerEnv: "1"}}
	mgr := NewManagerWithConfig(&Config{Servers: map[string]ServerConfig{"first": server, "second": server}})
	defer mgr.StopAll()
	var deliveries atomic.Int32
	both := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	mgr.SetCatalogueChangeHandler(func(event CatalogueEvent) {
		if deliveries.Add(1) == 2 {
			close(both)
		}
		select {
		case <-ctx.Done():
		case <-both:
		}
	})
	for range 2 {
		failures := mgr.Ensure(ctx, []string{"first", "missing", "second"})
		if !reflect.DeepEqual(failures, map[string]string{"missing": "not configured"}) || ctx.Err() != nil {
			t.Fatalf("Ensure: %v, context: %v", failures, ctx.Err())
		}
		if deliveries.Load() != 2 {
			t.Fatalf("catalogue deliveries: %d", deliveries.Load())
		}
	}
}

func TestEnsureFailureDoesNotExposeTransportDetails(t *testing.T) {
	mgr := NewManagerWithConfig(&Config{Servers: map[string]ServerConfig{"broken": {Command: "missing-secret-command"}}})
	defer mgr.StopAll()
	if got := mgr.Ensure(t.Context(), []string{"broken"})["broken"]; got != "connection failed" {
		t.Fatalf("unsafe or missing failure: %q", got)
	}
}
