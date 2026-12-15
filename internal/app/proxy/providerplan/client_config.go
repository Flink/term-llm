package providerplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/term-llm/term-llm/internal/proxyprofile"
)

// ClientConfigValidation is the canonical JSON/YAML and advertised preview
// projection returned by POST /_proxy/api/provider-config/validate.
type ClientConfigValidation struct {
	Config         proxyprofile.ClientProviderConfig  `json:"config"`
	ConfigYAML     string                             `json:"config_yaml"`
	Advertised     *proxyprofile.ClientProviderConfig `json:"advertised"`
	AdvertisedYAML string                             `json:"advertised_yaml"`
}

// MergeClientConfigUpdates parses and applies raw provider client config YAML
// updates onto providers, rejecting unknown or relay providers.
func MergeClientConfigUpdates(providers map[string]Provider, updates map[string]string) error {
	for id, raw := range updates {
		p, ok := providers[id]
		if !ok {
			return fmt.Errorf("unknown provider %s", id)
		}
		if p.Family == RelayFamily && strings.TrimSpace(raw) != "" {
			return fmt.Errorf("relay providers cannot have client configuration")
		}
		p.Client = nil
		if strings.TrimSpace(raw) != "" {
			cfg, err := proxyprofile.ParseClientProviderYAML([]byte(raw))
			if err != nil {
				return fmt.Errorf("provider config %s: %w", id, err)
			}
			if !cfg.IsZero() {
				p.Client = &cfg
			}
		}
		providers[id] = p
	}
	return nil
}

// ValidateClientConfigDraft strictly parses exactly one of yamlRaw or cfgRaw,
// enforces the 64 KiB canonical YAML cap, and renders both canonical YAML and
// the full-capability advertised preview.
func ValidateClientConfigDraft(yamlRaw, cfgRaw json.RawMessage) (ClientConfigValidation, int, error) {
	cfg, err := parseClientConfigDraft(yamlRaw, cfgRaw)
	if err != nil {
		return ClientConfigValidation{}, http.StatusBadRequest, err
	}
	configYAML, err := proxyprofile.MarshalClientProviderYAML(cfg)
	if err != nil {
		return ClientConfigValidation{}, http.StatusInternalServerError, errors.New("Could not render provider config YAML")
	}
	if len(configYAML) > proxyprofile.MaxClientProviderYAMLBytes {
		return ClientConfigValidation{}, http.StatusBadRequest, errors.New("provider config YAML exceeds 64 KiB")
	}
	advertised := cfg.AdvertisedFor(map[string]bool{
		proxyprofile.StallGuardDiscoveryCapability: true,
	})
	var advertisedYAML string
	if advertised != nil {
		advertisedYAML, err = proxyprofile.MarshalClientProviderYAML(*advertised)
		if err != nil {
			return ClientConfigValidation{}, http.StatusInternalServerError, errors.New("Could not render advertised provider config YAML")
		}
	}
	return ClientConfigValidation{
		Config:         cfg,
		ConfigYAML:     configYAML,
		Advertised:     advertised,
		AdvertisedYAML: advertisedYAML,
	}, 0, nil
}

func parseClientConfigDraft(yamlRaw, cfgRaw json.RawMessage) (proxyprofile.ClientProviderConfig, error) {
	hasYAML := len(yamlRaw) > 0
	hasConfig := len(cfgRaw) > 0
	if hasYAML && hasConfig {
		return proxyprofile.ClientProviderConfig{}, errors.New("Provide either yaml or config, not both")
	}
	if !hasYAML && !hasConfig {
		return proxyprofile.ClientProviderConfig{}, errors.New("Provide either yaml or config")
	}
	if hasYAML {
		trimmed := bytes.TrimSpace(yamlRaw)
		if len(trimmed) == 0 || trimmed[0] != '"' {
			return proxyprofile.ClientProviderConfig{}, errors.New("yaml must be a string")
		}
		var yamlText string
		if err := json.Unmarshal(trimmed, &yamlText); err != nil {
			return proxyprofile.ClientProviderConfig{}, errors.New("yaml must be a string")
		}
		return proxyprofile.ParseClientProviderYAML([]byte(yamlText))
	}
	trimmed := bytes.TrimSpace(cfgRaw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
		return proxyprofile.ClientProviderConfig{}, errors.New("config must be a JSON object")
	}
	return proxyprofile.ParseClientProviderJSON(trimmed)
}
