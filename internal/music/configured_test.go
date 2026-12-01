package music

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/config"
)

func TestConfiguredGeminiCredentialScope(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "ambient-key")
	t.Setenv("TEST_MUSIC_CUSTOM_GEMINI_KEY", "custom-key")
	t.Setenv("TEST_MUSIC_UNSET_GEMINI_KEY", "")
	const customRoot = "https://gateway.invalid/gemini"
	for _, tc := range []struct {
		name string
		pc   config.ProviderConfig
		key  string
		err  string
	}{
		{name: "default root can use ambient key", key: "ambient-key"},
		{name: "custom root rejects ambient key", pc: config.ProviderConfig{BaseURL: customRoot, ResolvedAPIKey: "ambient-key"}, err: "requires an explicit providers.gemini.api_key"},
		{name: "empty explicit key does not fall back", pc: config.ProviderConfig{BaseURL: customRoot, APIKey: "$TEST_MUSIC_UNSET_GEMINI_KEY"}, err: "requires an explicit providers.gemini.api_key"},
		{name: "explicit environment reference is allowed", pc: config.ProviderConfig{BaseURL: customRoot, APIKey: "$TEST_MUSIC_CUSTOM_GEMINI_KEY"}, key: "custom-key"},
		{name: "proxy token stays bound to its root", pc: config.ProviderConfig{BaseURL: customRoot, ProxyBinding: customRoot, ResolvedAPIKey: "proxy-token"}, key: "proxy-token"},
		{name: "proxy token not sent to a different root", pc: config.ProviderConfig{BaseURL: customRoot, ProxyBinding: "https://proxy.invalid/gemini", ResolvedAPIKey: "proxy-token"}, err: "invalid credential proxy binding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{Providers: map[string]config.ProviderConfig{"gemini": tc.pc}}
			p, err := NewConfiguredGeminiProvider(cfg, "gemini")
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.apiKey != tc.key {
				t.Fatal("provider used a different credential source")
			}
		})
	}
}

func TestConfiguredProvidersRequests(t *testing.T) {
	for _, name := range []string{"venice", "elevenlabs"} {
		t.Run(name, func(t *testing.T) {
			var path string
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { path = r.URL.Path; http.Error(w, "test", 400) }))
			defer s.Close()
			cfg := &config.Config{}
			if name == "venice" {
				cfg.Music.Venice.BaseURL = s.URL + "/proxy/"
				p, err := NewConfiguredVeniceProvider(cfg, "key")
				if err != nil {
					t.Fatal(err)
				}
				_, _ = p.Generate(context.Background(), Request{Prompt: "hi"})
			} else {
				cfg.Music.ElevenLabs.BaseURL = s.URL + "/proxy/"
				p, err := NewConfiguredElevenLabsProvider(cfg, "key")
				if err != nil {
					t.Fatal(err)
				}
				_, _ = p.Generate(context.Background(), Request{Prompt: "hi"})
			}
			want := "/proxy/audio/queue"
			if name == "elevenlabs" {
				want = "/proxy/v1/music"
			}
			if path != want {
				t.Fatalf("path %q want %q", path, want)
			}
		})
	}
}
