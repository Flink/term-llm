package browserauth

import (
	"strings"
	"testing"
	"time"

	"github.com/term-llm/term-llm/internal/passkeyauth"
)

func TestNativeVerifierGrammar(t *testing.T) {
	for value, want := range map[string]bool{
		strings.Repeat("a", 42):            false,
		strings.Repeat("a", 43):            true,
		strings.Repeat("a", 128):           true,
		strings.Repeat("a", 129):           false,
		strings.Repeat("-._~", 11):         true,
		strings.Repeat("a", 42) + "+":      false,
		strings.Repeat("a", 42) + "é":      false,
		strings.Repeat("a", 42) + " ":      false,
		strings.Repeat("A1z9", 10) + "_Z~": true,
	} {
		if got := validNativeVerifier(value); got != want {
			t.Errorf("validNativeVerifier(%q)=%v want %v", value, got, want)
		}
	}
}

func TestNativeHandoffTicketCapacity(t *testing.T) {
	var tickets nativeHandoffTickets
	now := time.Now()
	tickets.Now = func() time.Time { return now }
	tickets.ByHash = make(map[[32]byte]nativeHandoffTicket)
	for i := range nativeTicketCapacity {
		var hash [32]byte
		hash[0], hash[1] = byte(i>>8), byte(i)
		tickets.ByHash[hash] = nativeHandoffTicket{expiresAt: now.Add(NativeTicketLifetime)}
	}
	if _, ok := tickets.Issue(passkeyauth.Principal{SessionID: "test"}, NativeChallengeFor("native-test-verifier-0123456789abcdefghijklmnopqrstuvwxyz"), "scope"); ok || len(tickets.ByHash) != nativeTicketCapacity {
		t.Fatal("issued beyond bounded capacity")
	}
	now = now.Add(NativeTicketLifetime)
	if _, ok := tickets.Issue(passkeyauth.Principal{SessionID: "test"}, NativeChallengeFor("native-test-verifier-0123456789abcdefghijklmnopqrstuvwxyz"), "scope"); !ok || len(tickets.ByHash) != 1 {
		t.Fatal("expired tickets did not release capacity")
	}
}
