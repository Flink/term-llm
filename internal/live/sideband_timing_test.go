package live

import (
	"testing"
	"time"
)

func TestSidebandBackoffDefaultsAndOverrides(t *testing.T) {
	for _, delay := range []time.Duration{0, -time.Second, 5 * time.Millisecond} {
		want := 250 * time.Millisecond
		if delay > 0 {
			want = delay
		}
		if got := (sidebandConfig{InitialBackoff: delay}).initialBackoff(); got != want {
			t.Errorf("ChatGPT backoff %s: got %s, want %s", delay, got, want)
		}
		if got := (openAISidebandConfig{InitialBackoff: delay}).initialBackoff(); got != want {
			t.Errorf("OpenAI backoff %s: got %s, want %s", delay, got, want)
		}
	}
}
