package config

import (
	"fmt"

	"github.com/term-llm/term-llm/internal/proxyclient"
	"github.com/term-llm/term-llm/internal/proxyprofile"
)

// classifyProxyBinding lives alongside source configuration, so resolving a
// managed classifier never overwrites or serializes a local vendor credential.
type classifyProxyBinding struct {
	provider string
	route    string
	backend  string
	endpoint string
	token    string
}

// proxyClassifyDefault records the applicable defaults.classify route bound
// from the current proxy discovery response.
type proxyClassifyDefault struct {
	selector string
	provider string
	route    string
	endpoint string
	token    string
}

// ProxyConnection returns a managed classifier's approved endpoint and token.
// An explicitly selected but ungranted profile errors before any local vendor
// credentials or endpoints can be resolved.
func (p ClassifyProviderConfig) ProxyConnection() (endpoint, token string, managed bool, err error) {
	b := p.proxyBinding
	if b.provider == "" {
		return "", "", false, nil
	}
	if b.endpoint == "" {
		return "", "", true, fmt.Errorf("proxy classification provider %q is not enabled and granted to this client", b.provider)
	}
	return b.endpoint, b.token, true, nil
}

// CredentialsConfigured checks for a managed grant or direct credential
// references without resolving a secret.
func (p ClassifyProviderConfig) CredentialsConfigured() bool {
	if b := p.proxyBinding; b.provider != "" {
		return b.endpoint != ""
	}
	return p.Key().Configured() && (p.Type != ClassifyProviderCloudflare || p.AccountIDRef().Configured())
}

func (c *ClassifyConfig) bindProxy(root, token string, requested []string, catalog *proxyDiscoveryCatalog, direct map[string]bool, served map[proxyDiscoveredDefault]proxyprofile.Profile) []proxyclient.Binding {
	if requested == nil {
		// Discover only granted classifier routes. Explicit selections also
		// bind missing routes so they fail closed rather than using local keys.
		for id, provider := range catalog.Providers {
			if provider.Family == "classification" && !direct[id] && len(provider.Routes) > 0 {
				requested = append(requested, id)
			}
		}
	}
	c.proxyBindings = nil
	c.proxyDefault = proxyClassifyDefault{}
	var bindings []proxyclient.Binding
	for _, id := range requested {
		provider := catalog.Providers[id]
		profile := id // Missing canonical selections still get an unavailable binding.
		granted := provider.Family == "classification" && len(provider.Routes) == 1
		if granted {
			profile = provider.Routes[0].Profile
		}
		p, known := proxyprofile.ByID(profile)
		if !known || p.ClassifyProvider == "" || p.Gate != "" {
			continue
		}
		b := classifyProxyBinding{provider: id, backend: p.ClassifyProvider}
		if granted {
			r := discoveredProxyRoute{provider: provider, route: provider.Routes[0]}
			b.route = r.route.Name
			b.endpoint = r.endpoint(root)
			b.token = token
			served[r.identity()] = p
			bindings = append(bindings, proxyclient.Binding{Root: b.endpoint, Token: token, Kind: "classification:" + id})
		}
		if c.proxyBindings == nil {
			c.proxyBindings = make(map[string]classifyProxyBinding)
		}
		c.proxyBindings[p.DefaultSelector(id, "classify")] = b
	}
	return bindings
}
