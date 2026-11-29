package engine

import (
	"testing"
	"time"
)

func TestCodeModeOutputSettleDefaultsAndOverrides(t *testing.T) {
	if got := (&codeModeAsyncCell{}).outputSettleDuration(); got != 20*time.Millisecond {
		t.Fatalf("missing sessions: got %s, want 20ms", got)
	}
	for _, delay := range []time.Duration{0, -time.Second, time.Millisecond} {
		cell := &codeModeAsyncCell{sessions: &codeModeSessions{outputSettle: delay}}
		want := 20 * time.Millisecond
		if delay > 0 {
			want = delay
		}
		if got := cell.outputSettleDuration(); got != want {
			t.Errorf("settle delay %s: got %s, want %s", delay, got, want)
		}
	}
}
