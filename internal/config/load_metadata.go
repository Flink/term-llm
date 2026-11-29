package config

import (
	"fmt"
	"slices"

	"github.com/term-llm/term-llm/internal/proxyprofile"
)

// LoadWithoutCredentials loads settings without resolving credentials for the
// default inference provider. Configured proxy routes are still materialized.
func LoadWithoutCredentials() (*Config, error) { return loadUnresolved() }

// LoadSetupSnapshot decodes captured config bytes using normal file defaults
// and validation. It only checks proxy syntax; it does not resolve credentials,
// contact proxy endpoints, or register runtime routes. Do not use it for inference.
func LoadSetupSnapshot(path string, data []byte) (*Config, error) {
	file, err := parseFileSettings(path, data)
	if err != nil {
		return nil, err
	}
	return decodeConfig(file, validateSetupProxySyntax)
}

func validateSetupProxySyntax(c *Config, file *fileSettings) error {
	if err := c.Proxy.readProviderSelection(file); err != nil {
		return err
	}
	if tag := c.Proxy.Tag; tag != "" {
		if err := proxyprofile.ValidateCallerTag(tag); err != nil {
			return err
		}
	}
	if c.Proxy.URL == "" {
		if c.Proxy.Token != "" || len(c.Proxy.Direct) > 0 || len(c.Proxy.Providers) > 0 {
			return fmt.Errorf("proxy.url is required when proxy settings are present")
		}
	} else {
		if _, err := parseProxyRoot(c.Proxy.URL); err != nil {
			return err
		}
		if err := c.validateProxyProviderSelectionSyntax(); err != nil {
			return err
		}
	}
	return validateSetupProviderProxies(c, file)
}

func validateSetupProviderProxies(c *Config, file *fileSettings) error {
	for name, pc := range c.Providers {
		if pc.Proxy == nil && file.has("providers."+name+".proxy") {
			pc.Proxy = &ProviderProxyConfig{}
		}
		if pc.Proxy == nil {
			continue
		}
		if InferProviderType(name, pc.Type) != ProviderTypeClaudeBin ||
			c.Proxy.Providers == nil && c.Proxy.URL != "" || slices.Contains(c.Proxy.Providers, name) {
			return fmt.Errorf("invalid provider proxy selection")
		}
		u, err := parseProxyRoot(pc.Proxy.URL)
		if err != nil {
			return err
		}
		if _, err := canonicalProviderProxyRoot(u); err != nil {
			return err
		}
		if !Cred(pc.Proxy.Token).Configured() {
			return fmt.Errorf("provider proxy token is required")
		}
		c.Providers[name] = pc
	}
	return nil
}
