package music

import (
	"fmt"
	"strings"

	"github.com/term-llm/term-llm/internal/config"
)

// IsGeminiProvider reports whether name selects the built-in Gemini provider
// or a configured Gemini account alias.
func IsGeminiProvider(cfg *config.Config, name string) bool {
	if cfg != nil {
		if pc := cfg.GetProviderConfig(name); pc != nil {
			return config.InferProviderType(name, pc.Type) == config.ProviderTypeGemini
		}
	}
	return name == "gemini"
}

// GeminiModel resolves the selected model, defaulting to the short clip rather
// than running a provider's default chat model as a music request.
func GeminiModel(cfg *config.Config, name, override string) string {
	if override = strings.TrimSpace(override); override != "" {
		return strings.TrimPrefix(config.UpstreamModelForProviderModel(cfg, name, override), "models/")
	}
	if cfg == nil {
		return lyriaClip
	}
	if pc := cfg.GetProviderConfig(name); pc != nil && strings.TrimSpace(pc.Model) != "" {
		model := strings.TrimPrefix(config.UpstreamModelForProviderModel(cfg, name, pc.Model), "models/")
		if strings.HasPrefix(model, "lyria-") {
			return model
		}
	}
	return lyriaClip
}

// NewConfiguredGeminiProvider uses the selected Gemini account's endpoint and
// credentials. An explicit alias never falls back to the default account.
func NewConfiguredGeminiProvider(cfg *config.Config, name string) (*GeminiProvider, error) {
	if cfg == nil || !IsGeminiProvider(cfg, name) {
		return nil, fmt.Errorf("provider %q is not configured with type gemini", name)
	}
	if cfg.ProviderDisabled(name) {
		return nil, fmt.Errorf("provider %q is disabled in config", name)
	}
	if err := cfg.ProviderNotEnabledError(name); err != nil {
		return nil, err
	}
	pc := cfg.Providers[name]
	if cfg.ProviderProxyUnavailable(name) {
		return nil, fmt.Errorf("Gemini provider %q has no available credential proxy route", name)
	}
	root, err := config.ResolveBaseURL("providers."+name+".base_url", pc.BaseURL, geminiMusicBaseURL)
	if err != nil {
		return nil, err
	}
	apiKey, err := geminiMusicKey(name, pc)
	if err != nil {
		return nil, err
	}
	return newGeminiProvider(apiKey, root), nil
}

func geminiMusicKey(name string, pc config.ProviderConfig) (string, error) {
	path := "providers." + name + ".api_key"
	if pc.ProxyBinding != "" {
		if key := strings.TrimSpace(pc.ResolvedAPIKey); pc.ProxyBinding == pc.BaseURL && key != "" {
			return key, nil
		}
		return "", fmt.Errorf("Gemini provider %q has an invalid credential proxy binding", name)
	}
	customRoot := strings.TrimSpace(pc.BaseURL) != ""
	ref := config.Cred(pc.APIKey)
	if name == "gemini" && !customRoot {
		ref = config.Cred(pc.APIKey, "GEMINI_API_KEY")
	}
	key, err := ref.Resolve()
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if key == "" {
		if customRoot {
			return "", fmt.Errorf("Gemini music at a custom base_url requires an explicit %s", path)
		}
		if name == "gemini" {
			return "", fmt.Errorf("GEMINI_API_KEY is not set; set it or configure %s", path)
		}
		return "", fmt.Errorf("configure %s to select the intended Gemini account", path)
	}
	return key, nil
}

// NewConfiguredVeniceProvider configures the Venice music API root.
func NewConfiguredVeniceProvider(cfg *config.Config, apiKey string) (*VeniceProvider, error) {
	root, err := cfg.ProviderBaseURL("venice", cfg.Music.Venice.BaseURL, veniceBaseURL)
	if err != nil {
		return nil, fmt.Errorf("music.venice.base_url: %w", err)
	}
	p := NewVeniceProvider(apiKey)
	p.baseURL = root
	return p, nil
}

// NewConfiguredElevenLabsProvider configures the ElevenLabs music API root.
func NewConfiguredElevenLabsProvider(cfg *config.Config, apiKey string) (*ElevenLabsProvider, error) {
	root, err := cfg.ProviderBaseURL("elevenlabs", cfg.Music.ElevenLabs.BaseURL, elevenLabsBaseURL)
	if err != nil {
		return nil, fmt.Errorf("music.elevenlabs.base_url: %w", err)
	}
	p := NewElevenLabsProvider(apiKey)
	p.baseURL = root
	return p, nil
}
