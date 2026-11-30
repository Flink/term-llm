package moneytimeline

import (
	"cmp"
	"strings"

	"github.com/term-llm/term-llm/internal/app/proxy/pricing"
	"github.com/term-llm/term-llm/internal/app/proxy/usagetap"
)

const maxMoneyMicros = pricing.MaxMoneyMicros

type timelinePlanCost struct {
	micros   int64
	complete int64 // Floors are already counted in unknownCost.
}
type Aggregate struct {
	Label     string
	first     firstRow
	Cost      map[string]int64
	costCount map[string]int64
	Estimated map[string]bool
	// Keep Plan estimates separate so they cannot displace existing plotted costs on overflow.
	planCost                         map[string]timelinePlanCost
	Tokens                           int64
	TokenParts                       TokenParts
	TokenKnown                       bool
	tokenCount                       int64
	UnknownCost, UnknownTokens, Plan int64
}

func NewAggregate(label string) *Aggregate {
	return &Aggregate{Label: label, Cost: map[string]int64{}, costCount: map[string]int64{}, Estimated: map[string]bool{}}
}

func GroupIdentity(rec MoneyRecord, caller, route, group string) (string, string) {
	if group == "client" {
		key := cmp.Or(rec.DeviceID, caller)
		label := cmp.Or(rec.Device, "Unknown client")
		if rec.Tag != "" {
			return key + "\x00" + rec.Tag, label + " · " + rec.Tag
		}
		return key, label
	}
	if group == "provider" {
		// Label by the configured name: brand names collide across distinct
		// providers (anthropic and claude-bin, or two Anthropic accounts).
		key := cmp.Or(rec.Provider, route)
		return key, cmp.Or(strings.TrimSpace(key), "Unknown provider")
	}
	if group == "model" {
		model := timelineModel(rec)
		return "model:" + model, cmp.Or(model, "Unknown model")
	}
	return "total", "Total"
}

func timelineModel(rec MoneyRecord) string {
	if rec.Usage != nil {
		if rec.Usage.Usage.Ambiguous {
			return ""
		}
		if model := rec.Usage.Usage.Model; model != "" {
			return model
		}
	}
	// A stored plan estimate can preserve the response identity when the
	// original usage snapshot is no longer available.
	if equivalent := rec.Money.APIEquivalent; equivalent != nil {
		return equivalent.Model
	}
	return ""
}

func supportedTimelineProtocol(p usagetap.Protocol) bool {
	switch p {
	case usagetap.Responses, usagetap.ChatCompletions, usagetap.Messages, usagetap.Bedrock, usagetap.Gemini, usagetap.Ollama:
		return true
	default:
		return false
	}
}

func AccumulateRecord(a *Aggregate, rec MoneyRecord, currencies map[string]bool) {
	accumulateTimelineCost(a, rec.Money, currencies)
	if rec.Usage == nil || rec.Usage.Usage.Source != usagetap.Reported || !supportedTimelineProtocol(rec.Usage.Protocol) {
		a.UnknownTokens++
		return
	}
	mi := pricing.InputFromUsage(pricing.MoneyInput{}, *rec.Usage)
	values := []int64{mi.InputTokens, mi.OutputTokens, mi.CacheReadTokens, mi.CacheWriteTokens}
	total := int64(0)
	for _, value := range values {
		if value < 0 || total > maxMoneyMicros-value {
			a.UnknownTokens++
			return
		}
		total += value
	}
	if a.Tokens > maxMoneyMicros-total {
		a.UnknownTokens++
		return
	}
	// Count the same evidence in the total and the breakdown, or in neither.
	a.Tokens += total
	a.TokenParts.Input += mi.InputTokens
	a.TokenParts.Output += mi.OutputTokens
	a.TokenParts.CacheRead += mi.CacheReadTokens
	a.TokenParts.CacheWrite += mi.CacheWriteTokens
	a.TokenKnown = true
	a.tokenCount++
}

func accumulateTimelineCost(a *Aggregate, m pricing.Money, currencies map[string]bool) {
	if m.Billing == "plan" {
		a.Plan++
		// As in the summary, a request known not to have been dispatched
		// does not reduce estimate coverage.
		if m.Kind != "no_charge_expected" {
			accumulateTimelinePlanCost(a, m.APIEquivalent, currencies)
		}
		return
	}
	if m.Billing == "pay_as_you_go" && m.Amount != nil && *m.Amount >= 0 && *m.Amount <= maxMoneyMicros && pricing.ValidMoneyMetadata(m.Currency, m.Source, m.AsOf) && (m.Kind == "charged" || m.Kind == "estimated" || m.Kind == "estimated_floor") {
		if *m.Amount > maxMoneyMicros-a.Cost[m.Currency] {
			a.UnknownCost++
			a.Estimated[m.Currency] = true
		} else {
			a.Cost[m.Currency] += *m.Amount
			if a.costCount != nil {
				a.costCount[m.Currency]++
			}
			if currencies != nil {
				currencies[m.Currency] = true
			}
			if m.Kind != "charged" {
				a.Estimated[m.Currency] = true
			}
			if m.Kind == "estimated_floor" {
				a.UnknownCost++
			}
		}
	} else if m.Billing != "local" && m.Kind != "no_charge_expected" {
		a.UnknownCost++
	}
}

func accumulateTimelinePlanCost(a *Aggregate, e *pricing.APIEquivalent, currencies map[string]bool) {
	// Mirror addAPIEquivalent's frozen evidence checks: no repricing,
	// and a partial estimate must establish a positive lower bound.
	if e == nil || (e.Kind != "estimated" && e.Kind != "estimated_floor") || e.Amount == nil ||
		*e.Amount < 0 || *e.Amount > maxMoneyMicros || !pricing.ValidMoneyMetadata(e.Currency, e.Source, e.AsOf) ||
		(e.Kind == "estimated_floor" && *e.Amount == 0) {
		a.UnknownCost++
		return
	}
	current := a.planCost[e.Currency]
	overflow := *e.Amount > maxMoneyMicros-current.micros
	if e.Kind == "estimated_floor" || overflow {
		a.UnknownCost++
	}
	if overflow {
		return
	}
	if a.planCost == nil {
		a.planCost = make(map[string]timelinePlanCost)
	}
	current.micros += *e.Amount
	if e.Kind == "estimated" {
		current.complete++
	}
	a.planCost[e.Currency] = current
	if currencies != nil {
		currencies[e.Currency] = true
	}
}
