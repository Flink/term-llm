package proxy

import (
	"maps"
	"net/http"

	"github.com/term-llm/term-llm/internal/app/proxy/providerplan"
)

// A test never publishes a snapshot or temporarily creates a stored credential.
// Release the configuration lock before discovery and all network operations.
func (s *Service) providerDraftAPI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision int64              `json:"revision"`
		Draft    providerplan.Draft `json:"draft"`
		checkOptions
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.mu.RLock()
	current, ok := s.snap, s.checkConfigEdit(w, in.Revision)
	s.mu.RUnlock()
	if !ok {
		return
	}
	c, secrets, name, ok := current.prepareDraft(w, in.Draft)
	if !ok {
		return
	}
	draft, err := current.recompile(c, secrets)
	if err == nil {
		err = s.validateAccounts(draft)
	}
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if in.Draft.Route != nil {
		// An edit must test that exact route, never a sibling selected by provider ID.
		route := draft.routeByName(in.Draft.Route.Name)
		if route == nil {
			fail(w, 400, "Draft route not found")
			return
		}
		draft.routes = []activeRoute{*route}
	}
	result := s.checkProvider(r, draft, name, in.checkOptions, true)
	// An unchanged live route must never inherit a test from an unrelated
	// save. Account identity and per-client values aren't part of this digest.
	if ar := draft.routeByName(result.Route); ar != nil && ar.Account == "" && len(ar.ClientValues) == 0 {
		old := current.routeByName(result.Route)
		if old == nil || old.healthFingerprint != ar.healthFingerprint {
			s.mu.RLock()
			if s.snap == current {
				s.health.RememberDraft(ar.Name, ar.healthFingerprint, result.OK)
			}
			s.mu.RUnlock()
		}
	}
	jsonReply(w, http.StatusOK, result)
}

func (snap *snapshot) prepareDraft(w http.ResponseWriter, d providerplan.Draft) (Config, map[string]material, string, bool) {
	if d.Create != nil && d.ConfigYAML == "" && d.Route == nil && d.Value == "" && d.Secret == "" && d.Replace == "" {
		c, secrets, _, ok := snap.prepareProvider(w, *d.Create)
		return c, secrets, d.Create.Name, ok
	}
	c := snap.config
	if d.Route != nil {
		// Test the candidate as enabled so an operator can verify it before enabling it live.
		d.Route.Enabled = true
	}
	plan := providerplan.Plan{Routes: c.Routes, Providers: c.Providers}
	if err := plan.EditRoute(d); err != nil {
		fail(w, 400, err.Error())
		return Config{}, nil, "", false
	}
	c.Routes, c.Providers = plan.Routes, plan.Providers
	if d.ConfigYAML != "" {
		if _, exists := snap.config.Providers[d.Route.Provider]; exists {
			fail(w, 400, "Only new providers accept a client configuration here")
			return Config{}, nil, "", false
		}
		if err := mergeProviderConfigUpdates(c.Providers, map[string]string{d.Route.Provider: d.ConfigYAML}); err != nil {
			fail(w, 400, err.Error())
			return Config{}, nil, "", false
		}
	}
	secrets := snap.secrets
	if d.Value != "" {
		if !validSecretValue(d.Value) {
			fail(w, 400, "Enter a nonempty single-line secret (maximum 16 KiB)")
			return Config{}, nil, "", false
		}
		secrets = map[string]material{}
		maps.Copy(secrets, snap.secrets)
		secrets[d.Secret] = material{Value: d.Value}
	}
	return c, secrets, d.Route.Provider, true
}
