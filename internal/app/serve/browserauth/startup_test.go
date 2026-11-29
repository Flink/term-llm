package browserauth

import (
	"fmt"

	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHubPasskeyGlobalRateLimiter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := NewAuthLimiter(func() time.Time { return now })
	for i := 0; i < 20; i++ {
		if !limiter.allow(fmt.Sprintf("192.0.2.%d:1", i+1)) {
			t.Fatalf("global request %d denied", i)
		}
	}
	if limiter.allow("198.51.100.1:1") {
		t.Fatal("global burst exceeded")
	}
	now = now.Add(600 * time.Millisecond)
	if !limiter.allow("198.51.100.1:1") {
		t.Fatal("global token did not refill")
	}
}

func TestHubPasskeyRateLimiter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := NewAuthLimiter(func() time.Time { return now })
	for i := 0; i < 5; i++ {
		if !limiter.allow("192.0.2.1:1234") {
			t.Fatalf("request %d denied", i)
		}
	}
	if limiter.allow("192.0.2.1:9999") {
		t.Fatal("per-address burst exceeded")
	}
	now = now.Add(6 * time.Second)
	if !limiter.allow("192.0.2.1:1") {
		t.Fatal("token did not refill")
	}
}

func TestLockHubPasskeyStateExcludesOverlappingHub(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "auth")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	authFile := filepath.Join(dir, "auth.json")
	unlock, err := lockHubPasskeyState(authFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockHubPasskeyState(authFile); err == nil {
		t.Fatal("overlapping Hub acquired passkey state lock")
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	unlock, err = lockHubPasskeyState(authFile)
	if err != nil {
		t.Fatalf("passkey state remained locked: %v", err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}
