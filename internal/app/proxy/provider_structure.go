package proxy

import "github.com/term-llm/term-llm/internal/app/proxy/providerplan"

func providerRoutes(c Config) map[string][]Route { return providerplan.Group(c.Routes) }

var primaryProfile = providerplan.PrimaryProfile
var providerFamily = providerplan.Family

func validateConfigStructure(c Config) error {
	return (providerplan.Plan{Routes: c.Routes, Providers: c.Providers}).Validate(c.Defaults, len(c.Secrets))
}

// Only prune references to routes that actually disappeared. New dangling
// entries remain validation errors rather than being silently discarded.
func pruneDeletedRoutes(c *Config, previous []Route) {
	remaining := providerRoutes(*c)
	names := make(map[string]bool, len(c.Routes))
	for _, route := range c.Routes {
		names[route.Name] = true
	}
	for _, old := range previous {
		if len(remaining[old.Provider]) == 0 {
			delete(c.Providers, old.Provider)
		}
		if !names[old.Name] {
			for slot, name := range c.Defaults {
				if name == old.Name {
					delete(c.Defaults, slot)
				}
			}
		}
	}
}
