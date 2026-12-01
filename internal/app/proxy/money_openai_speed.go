package proxy

import (
	"fmt"
	"net/http"
	"time"

	"github.com/term-llm/term-llm/internal/app/proxy/pricing"
	"github.com/term-llm/term-llm/internal/app/proxy/usagetap"
	"github.com/term-llm/term-llm/internal/usage"
)

type moneyRequestEvidence struct {
	started                time.Time
	requestedTier          string // ChatGPT API comparisons only; never actual API money.
	requestTierObserved    bool
	requestTierUnavailable bool
}

func requestPricingEvidence(rec *Record, route Route) moneyRequestEvidence {
	var e moneyRequestEvidence
	meta := rec.RequestMeta
	// A WS server creation time is not the request time; only a matched
	// client response.create can attest the date used for a promotion.
	if rec.Started > 0 && (rec.Status != http.StatusSwitchingProtocols || meta != nil && meta.Protocol == "responses") {
		e.started = time.UnixMilli(rec.Started)
	}
	if rec.Usage == nil || !usesRequestedChatGPTTier(route) {
		return e
	}
	e.requestedTier, e.requestTierObserved = observedResponsesRequestTier(rec)
	e.requestTierUnavailable = !e.requestTierObserved
	return e
}

func usesRequestedChatGPTTier(route Route) bool {
	return route.Billing == "plan" && isChatGPTAPIEquivalentEndpoint(route)
}

func observedResponsesRequestTier(rec *Record) (string, bool) {
	meta := rec.RequestMeta
	if meta == nil || meta.State != "observed" || meta.Protocol != "responses" || rec.Usage.Protocol != usagetap.Responses {
		return "", false
	}
	return meta.ServiceTier, true // Match an exact owner card before alias normalization.
}

func canonicalOpenAITier(tier string) string {
	if tier == "fast" {
		return "priority"
	}
	return tier
}

func isOpenAISpeedTier(tier string) bool {
	return canonicalOpenAITier(tier) == "priority" || tier == "ultrafast"
}

func finishOpenAISpeedMoney(in MoneyInput, observed *ObservedUsage, e moneyRequestEvidence, m Money) Money {
	if !singleReportedUsage(in, observed) || !openAISpeedUsageMatches(in, *observed, e.requestedTier != "") {
		m.Reason = "OpenAI Fast and Ultrafast prices require exact, complete single-response usage."
		return m
	}
	p, ok := usage.LookupOfflineOpenAISpeedPricing(in.Model, in.Tier, e.started)
	if !ok {
		m.Reason = fmt.Sprintf("No dated OpenAI rate for the exact response model %q and service tier %q at the request time.", in.Model, in.Tier)
		return m
	}
	total, ok := pricing.TotalInput(in)
	if !ok {
		return m
	}
	selected := p.Base
	if p.LongContextThreshold > 0 && total > p.LongContextThreshold {
		if p.LongContext == nil {
			m.Reason = "No published long-context rate for this OpenAI model and service tier."
			return m
		}
		selected = *p.LongContext
		p.Source += " (whole-request long-context rates)"
	}
	return priceOpenAISpeedTokens(in, p, selected, observed.Usage.CacheWrite)
}

func openAISpeedUsageMatches(in MoneyInput, obs ObservedUsage, requested bool) bool {
	u := obs.Usage
	return (obs.Protocol == usagetap.Responses || obs.Protocol == usagetap.ChatCompletions) &&
		u.Model == in.Model && (requested || canonicalOpenAITier(u.Tier) == in.Tier) && u.Input >= 0 && u.Output >= 0 &&
		u.CachedInput >= 0 && u.CachedInput <= u.Input && u.CacheWrite >= -1 && u.CacheWrite <= u.Input-u.CachedInput &&
		in.InputTokens == u.Input-u.CachedInput-max(u.CacheWrite, 0) && in.CacheReadTokens == u.CachedInput &&
		in.OutputTokens == u.Output && in.CacheWriteTokens == max(u.CacheWrite, 0)
}

func priceOpenAISpeedTokens(in MoneyInput, p usage.OfflinePricing, r usage.OfflineTokenPrices, writes int64) Money {
	card := MoneyRate{Provider: in.Provider, Model: in.Model, Tier: in.Tier, Currency: p.Currency, Source: p.Source, AsOf: p.AsOf,
		Input: &r.Input, Output: &r.Output, CacheRead: &r.CacheRead}
	if writes > 0 && r.CacheWrite == 0 {
		return Money{Billing: in.Billing, Kind: "unpriced", Reason: "No published cache-write rate for this OpenAI model and service tier."}
	}
	// Both published write tariffs exceed normal input. Without a count, the
	// input rate is a lower bound, not an assertion of zero writes. With a
	// count but no TTL, only the lowest published write rate (30m) is defensible.
	var floorReason string
	switch {
	case writes > 0:
		card.CacheWrite = &r.CacheWrite
		floorReason = "Cache-write TTL is not reported; lower bound uses the lowest published write rate (" + p.CacheWriteTTL + ")."
	case writes < 0 && r.CacheWrite > 0:
		floorReason = "Separate cache-write usage is not reported; lower bound excludes any cache-write premium."
	}
	if floorReason == "" {
		return CalculateMoney(in, []MoneyRate{card})
	}
	in.UsageState = "partial" // Mark the resulting dollar estimate as a lower bound, not the observed token counters.
	money := CalculateMoney(in, []MoneyRate{card})
	if money.Kind == "estimated_floor" {
		money.Reason = floorReason
	}
	return money
}
