package moneytimeline

import (
	"maps"
	"slices"
)

func BucketSeries(aggregates map[string]*Aggregate, currencies []string) []Series {
	series := make([]Series, 0, len(aggregates))
	for _, key := range slices.Sorted(maps.Keys(aggregates)) {
		series = append(series, SeriesFromAggregate(key, aggregates[key], currencies))
	}
	return series
}

func SeriesFromAggregate(key string, a *Aggregate, currencies []string) Series {
	series := Series{Key: key, Label: a.Label, Costs: []Cost{}, UnknownCost: a.UnknownCost, UnknownTokens: a.UnknownTokens, Plan: a.Plan}
	if a.TokenKnown {
		series.Tokens, series.TokenParts = new(a.Tokens), new(a.TokenParts)
	}
	for _, currency := range currencies {
		amount, hasCost := a.Cost[currency]
		cost := Cost{Currency: currency, Micros: amount, Estimated: a.Estimated[currency]}
		plan, hasPlan := a.planCost[currency]
		if hasPlan {
			// Keep the original plotted amount if adding plan estimates would
			// exceed the range that JSON consumers can represent exactly.
			if plan.micros > maxMoneyMicros-cost.Micros {
				series.UnknownCost += plan.complete
			} else {
				cost.Micros += plan.micros
				cost.Estimated = true
				cost.PlanEstimateMicros = &plan.micros
			}
		}
		if hasCost || cost.PlanEstimateMicros != nil {
			series.Costs = append(series.Costs, cost)
		}
	}
	return series
}

func SortedCurrencies(seen map[string]bool) []string {
	currencies := slices.AppendSeq(make([]string, 0, len(seen)), maps.Keys(seen))
	slices.Sort(currencies)
	return currencies
}
