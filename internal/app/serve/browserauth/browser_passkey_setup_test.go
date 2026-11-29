package browserauth

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"github.com/term-llm/term-llm/internal/passkeyauth"
)

func TestBrowserPasskeyStartupFailureReleasesLocks(t *testing.T) {
	endpoint, err := passkeyauth.ParseEndpoint(passkeyauth.EndpointOptions{PublicURL: "http://localhost/ui/"})
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	authFile := filepath.Join(t.TempDir(), "auth", "auth.json")
	failure := errors.New("bootstrap unavailable")
	opts := Options{UserName: "Web operator", Bootstrap: func(bool) ([]byte, string, error) { return nil, "", failure }}
	for i := 0; i < 2; i++ {
		_, _, _, err := Open(&stderr, endpoint, authFile, opts)
		if !errors.Is(err, failure) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
}
