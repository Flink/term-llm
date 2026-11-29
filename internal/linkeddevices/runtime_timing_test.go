package linkeddevices

import (
	"testing"
	"time"
)

func TestRuntimeRetryTimingDefaultsAndOverrides(t *testing.T) {
	for _, delay := range []time.Duration{0, -time.Second, 5 * time.Millisecond} {
		opts := Options{RenewRetryDelay: delay, ReconnectInitial: delay}
		want := 250 * time.Millisecond
		if delay > 0 {
			want = delay
		}
		if got := opts.renewRetryDelay(); got != want {
			t.Errorf("renew delay %s: got %s, want %s", delay, got, want)
		}
		if got := opts.reconnectInitial(); got != want {
			t.Errorf("reconnect delay %s: got %s, want %s", delay, got, want)
		}
	}
}
