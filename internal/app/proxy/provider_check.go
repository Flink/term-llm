package proxy

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/app/proxy/exchange"
	"github.com/term-llm/term-llm/internal/app/proxy/forwardhttp"
	"github.com/term-llm/term-llm/internal/app/proxy/grantscope"
	"github.com/term-llm/term-llm/internal/app/proxy/providercheck"
	"github.com/term-llm/term-llm/internal/app/proxy/providerhealth"
)

// probeRoute picks the provider's first enabled testable destination.
// Companion profiles have no probe, so this is the primary inference route.
func probeRoute(provider string, routes []activeRoute) (activeRoute, providercheck.Probe, bool) {
	for _, r := range routes {
		probe, testable := providercheck.ForProfile(r.Profile)
		if r.Provider != provider || !r.Enabled || !testable {
			continue
		}
		dest := r
		for _, rule := range r.rules {
			if rule.pathPrefix == "/" {
				dest = rule
			}
		}
		if dest.target != nil {
			dest.Name = r.Name
			return dest, probe, true
		}
	}
	return activeRoute{}, providercheck.Probe{}, false
}

type checkOptions struct {
	Input        string            `json:"input,omitempty"`
	Path         string            `json:"path,omitempty"`
	ClientID     string            `json:"client_id,omitempty"`
	ClientValues grantscope.Values `json:"client_values,omitempty"`
}

func (s *Service) providerCheckAPI(w http.ResponseWriter, r *http.Request, name string) {
	var in checkOptions
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	s.mu.RLock()
	snap := s.snap
	_, exists := snap.config.Providers[name]
	s.mu.RUnlock()
	if !exists {
		fail(w, 404, "Provider not found")
		return
	}
	if in.ClientValues != nil {
		fail(w, 400, "Saved relays use only approved client headers")
		return
	}
	result := s.checkProvider(r, snap, name, in, false)
	// Use the same precedence, timestamps and credential identity as the next state refresh.
	var health *providerhealth.Summary
	s.mu.RLock()
	if s.snap == snap && result.Route != "" && !result.Local {
		identities := map[string]string{}
		if accounts, err := s.store.accountInfosWithHealth(identities); err == nil {
			byName := accountsByName(accounts)
			summary := providerhealth.Evaluate(s.health, providerRouteSpecs(name, snap.routes, snap.secrets, byName, identities), accountStatesMap(byName))
			health = &summary
		}
	}
	s.mu.RUnlock()
	jsonReply(w, 200, struct {
		providercheck.Result
		Health *providerhealth.Summary `json:"health,omitempty"`
	}{result, health})
}

// Testing uses the same selected destination, policy and upstream credential
// transport as forwarding. Only unprofiled routes accept an operator-supplied path.
func (s *Service) checkProvider(r *http.Request, snap *snapshot, name string, in checkOptions, draft bool) providercheck.Result {
	if in.Path != "" {
		result := s.checkGET(r, snap, name, in, draft)
		if !draft {
			s.recordProviderTest(snap, nil, result)
		}
		return result
	}
	if len(in.Input) > 1024 || in.ClientID != "" || len(in.ClientValues) > 0 {
		return providercheck.Result{Local: true, Message: "Use a sample of up to 1024 bytes; client headers require a GET path"}
	}
	ar, probe, ok := probeRoute(name, snap.routes)
	if !ok {
		return providercheck.Untestable()
	}
	if !s.routePolicyAllows(ar, probe.Method, "/"+probe.Path) {
		return providercheck.PolicyDenied(ar.Name)
	}
	probe.Input = in.Input
	var custody *accountTransport
	var transport http.RoundTripper = s.transport
	if ar.Account != "" {
		custody = &accountTransport{service: s, base: s.transport, route: ar}
		transport = custody
	}
	target := providercheck.Target{Route: ar.Name, URL: ar.target, Header: ar.headers, Transport: transport}
	accountErrs := providercheck.AccountErrors{Unavailable: errAccountUnavailable, Limited: errAccountRefreshLimited}
	result := providercheck.Run(r.Context(), target, probe, accountErrs)
	if chat, ok := providercheck.ChatFallback(probe, snap.config.Providers[name].Client, result); ok && s.routePolicyAllows(ar, chat.Method, "/"+chat.Path) {
		result = providercheck.MergeChatFallback(result, providercheck.Run(r.Context(), target, chat, accountErrs), chat.Model())
	}
	if !ar.usesProviderCredential() && (result.Status == http.StatusUnauthorized || result.Status == http.StatusForbidden) {
		result.OutcomeOnly = true
	}
	if !draft {
		s.recordProviderTest(snap, custody, result)
	}
	// Even a catalog can reflect credentials in its IDs.
	for i, sample := range result.Sample {
		result.Sample[i] = s.redactPath(url.PathEscape(sample), "", snap)
	}
	return result
}

func (s *Service) checkGET(r *http.Request, snap *snapshot, name string, in checkOptions, draft bool) providercheck.Result {
	u, ok := forwardhttp.PreviewURL(http.MethodGet, in.Path)
	if !ok || len(in.Path) > 8192 || strings.HasPrefix(in.Path, "//") || in.Input != "" {
		return providercheck.Result{Local: true, Message: "Enter a slash-rooted path relative to the route, not a URL"}
	}
	for _, parent := range snap.routes {
		if parent.Provider != name || !parent.Enabled || parent.Profile != "" || parent.Account != "" {
			continue
		}
		local := parent.LocalPrefix + strings.TrimPrefix(u.EscapedPath(), "/")
		ar := snap.selectRoute(local)
		if ar == nil || ar.Name != parent.Name || ar.target == nil {
			break
		}
		path := ar.upstreamPath(local)
		if !ar.relayHeaders().QueryAllowed(u.RawQuery) || !s.routePolicyAllows(*ar, http.MethodGet, "/"+path) {
			return providercheck.Result{Local: true, Message: "Not sent: the route policy or managed query parameters block this GET"}
		}
		values, err := s.checkClientValues(r, *ar, in, draft)
		if err != nil {
			return providercheck.Result{Local: true, Message: err.Error()}
		}
		if limit := ar.RateLimitPerMinute; limit != nil && s.relayRates.RetryAfter(in.ClientID, ar.Name, *limit, time.Now()) > 0 {
			return providercheck.Result{Local: true, Message: "Not sent: relay rate limit exceeded"}
		}
		var transport http.RoundTripper = s.transport
		var exch *exchange.Transport
		if ar.exchange != nil {
			exch = &exchange.Transport{Base: transport, Source: ar.exchange, RouteOrigin: ar.origin, Header: ar.exchangeHeader}
			transport = exch
		}
		result := providercheck.Get(r.Context(), providercheck.Target{Route: ar.Name, URL: forwardhttp.DestinationURL(ar.target, path, u), Header: exchange.OutboundHeaders(ar.headers, values, ar.exchangeHeader), Transport: transport})
		if msg, outcomeOnly, forceLocal, failed := exch.CheckError(result.Local); failed {
			result.Message, result.OutcomeOnly = msg, outcomeOnly
			result.Local = result.Local || forceLocal
			return result
		}
		// A miss on an operator-selected path, including a forbidden resource,
		// isn't evidence that an otherwise healthy provider is down.
		result.OutcomeOnly = result.Status >= 300 && result.Status < 500 && result.Status != http.StatusTooManyRequests
		return result
	}
	return providercheck.Result{Local: true, Message: "No enabled custom route matches this GET"}
}

func (s *Service) checkClientValues(r *http.Request, ar activeRoute, in checkOptions, draft bool) (grantscope.Values, error) {
	if draft {
		if in.ClientID != "" {
			return nil, inputError("Draft tests require temporary header values, not a saved client")
		}
		return grantscope.ClientValues(ar.ClientValues, in.ClientValues)
	}
	if in.ClientID == "" && len(ar.ClientValues) == 0 {
		return nil, nil
	}
	values, granted, revoked, err := s.relayClientValues(r, ar, in.ClientID)
	if err != nil || !granted || revoked {
		return nil, inputError("Not sent: choose a client approved for this relay")
	}
	return values, nil
}
