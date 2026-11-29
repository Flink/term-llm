package serve

import (
	"testing"

	apphub "github.com/term-llm/term-llm/internal/app/serve/hub"
)

func TestHubCacheScopeFor(t *testing.T) {
	first := apphub.CacheScopeFor("random-state-id", "none")
	if len(first) != 24 || first != apphub.CacheScopeFor("random-state-id", "none") {
		t.Fatalf("scope must be opaque and deterministic: %q", first)
	}
	for _, scope := range []string{
		apphub.CacheScopeFor("different-state-id", "none"),
		apphub.CacheScopeFor("random-state-id", "bearer"),
		apphub.CacheScopeFor("random-state-id", "passkey"),
		uiCacheScopeFor("random-state-id", "none"),
	} {
		if first == scope {
			t.Fatal("identity, auth mode and domain separator must isolate scopes")
		}
	}
	if apphub.CacheScopeFor("", "none") != "" {
		t.Fatal("missing identity must disable persistence")
	}
}
