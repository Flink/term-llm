package proxy

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/term-llm/term-llm/internal/app/proxy/providerplan"
	"github.com/term-llm/term-llm/internal/proxyprofile"
)

var mergeProviderConfigUpdates = providerplan.MergeClientConfigUpdates

type clientProviderRoute struct {
	Name        string `json:"name"`
	LocalPrefix string `json:"local_prefix"`
	Profile     string `json:"profile"`
	WebSocket   bool   `json:"websocket"`
}

type clientProviderInfo struct {
	ID     string                             `json:"id"`
	Family string                             `json:"family"`
	Routes []clientProviderRoute              `json:"routes"`
	Config *proxyprofile.ClientProviderConfig `json:"config,omitempty"`
}

type clientProviderDefault struct {
	Provider string `json:"provider"`
	Route    string `json:"route"`
}

func (s *Service) serveClientProviders(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", proxyprofile.ClassificationDiscoveryHeader)
	s.serveClientQuery(w, r, func(w http.ResponseWriter, caller Caller) {
		s.clientProviders(w, caller, discoveryCapabilities(r.Header))
	})
}

func discoveryCapabilities(h http.Header) map[string]bool {
	capabilities := make(map[string]bool)
	for _, value := range h.Values(proxyprofile.ClassificationDiscoveryHeader) {
		for token := range strings.SplitSeq(value, ",") {
			capabilities[strings.TrimSpace(token)] = true
		}
	}
	return capabilities
}

// clientProviders serves caller-token-authenticated discovery for granted
// providers and their optional term-llm client_config metadata.
func (s *Service) clientProviders(w http.ResponseWriter, caller Caller, caps map[string]bool) {
	c := s.snap.config
	groups := providerRoutes(c)
	granted := make(map[string]string)
	byProvider := make(map[string][]clientProviderRoute)
	for _, ar := range s.snap.routes {
		if !ar.Enabled || ar.Relay {
			continue
		}
		var authority string
		if s.store.db.QueryRow("SELECT authority FROM grants WHERE caller=? AND route=?", caller.ID, ar.Name).Scan(&authority) != nil || authority != ar.authority {
			continue
		}
		byProvider[ar.Provider] = append(byProvider[ar.Provider], clientProviderRoute{ar.Name, ar.LocalPrefix, ar.Profile, ar.WebSocket})
	}
	providers := make([]clientProviderInfo, 0, len(byProvider))
	for _, id := range slices.Sorted(maps.Keys(byProvider)) {
		p := c.Providers[id]
		primary := primaryProfile(id, groups[id])
		family := providerFamily(p, primary)
		// Older clients reject the entire catalog if a classifier ID differs from its profile.
		if family == "classification" && (!caps[proxyprofile.ClassificationDiscoveryCapability] ||
			id != primary.ID && !caps[proxyprofile.ClassificationNamesCapability]) {
			continue
		}
		routes := byProvider[id]
		providers = append(providers, clientProviderInfo{id, family, routes, p.Client.AdvertisedFor(caps)})
		for _, r := range routes {
			granted[r.Name] = id
		}
	}
	defaults := make(map[string]clientProviderDefault)
	for slot, name := range c.Defaults {
		if provider, ok := granted[name]; ok && (slot != "classify" || caps[proxyprofile.ClassificationDefaultCapability]) {
			defaults[slot] = clientProviderDefault{provider, name}
		}
	}
	jsonReply(w, http.StatusOK, map[string]any{"revision": s.snap.revision, "providers": providers, "defaults": defaults})
}

func (s *Service) providerConfigAPI(w http.ResponseWriter, r *http.Request, path string) bool {
	switch {
	case path == "provider-config" && r.Method == http.MethodPut:
		s.updateProviderConfig(w, r)
	case path == "provider-config/parse" && r.Method == http.MethodPost:
		s.parseProviderConfig(w, r)
	case path == "provider-config/schema" && r.Method == http.MethodGet:
		jsonReply(w, http.StatusOK, proxyprofile.ClientConfigSchema())
	case path == "provider-config/validate" && r.Method == http.MethodPost:
		s.validateProviderConfig(w, r)
	default:
		return false
	}
	return true
}

func (s *Service) validateProviderConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		YAML   json.RawMessage `json:"yaml"`
		Config json.RawMessage `json:"config"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	res, status, err := providerplan.ValidateClientConfigDraft(in.YAML, in.Config)
	if err != nil {
		resp := struct {
			Error string `json:"error"`
			Path  string `json:"path,omitempty"`
		}{Error: err.Error()}
		var fieldErr *proxyprofile.FieldError
		if errors.As(err, &fieldErr) && fieldErr.Path != "" {
			resp.Path = fieldErr.Path
		}
		jsonReply(w, status, resp)
		return
	}
	jsonReply(w, http.StatusOK, res)
}

func (s *Service) updateProviderConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision int64  `json:"revision"`
		Provider string `json:"provider"`
		YAML     string `json:"yaml"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Provider = strings.TrimSpace(in.Provider)
	if !slug.MatchString(in.Provider) {
		fail(w, http.StatusBadRequest, "Provider ID must be a valid slug")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.checkConfigEdit(w, in.Revision) {
		return
	}
	nextCfg := s.snap.config
	nextCfg.Providers = maps.Clone(nextCfg.Providers)
	if err := mergeProviderConfigUpdates(nextCfg.Providers, map[string]string{in.Provider: in.YAML}); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	next, err := s.snap.recompile(nextCfg, s.snap.secrets)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err = s.store.saveConfigAndMoney(next); err != nil {
		fail(w, http.StatusServiceUnavailable, "Could not commit provider configuration; active config unchanged")
		return
	}
	s.publishSnapshotLocked(next)
	cfg := nextCfg.Providers[in.Provider].Client
	var rendered string
	if cfg != nil {
		rendered, _ = proxyprofile.MarshalClientProviderYAML(*cfg)
	}
	jsonReply(w, http.StatusOK, map[string]any{"revision": next.revision, "config": cfg, "config_yaml": rendered})
}

func (s *Service) parseProviderConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		YAML string `json:"yaml"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	parsed, err := proxyprofile.ImportTermLLMProviderYAML([]byte(in.YAML))
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	jsonReply(w, http.StatusOK, parsed)
}
