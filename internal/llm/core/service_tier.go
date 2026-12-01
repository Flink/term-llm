package core

import (
	"slices"
	"strings"
)

const (
	ServiceTierFast      = "priority"
	ServiceTierFastAlias = "fast"
	ServiceTierUltrafast = "ultrafast"
)

// ModelServiceTier describes an optional service tier advertised by a model catalog.
type ModelServiceTier struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// NormalizeServiceTier maps user-facing aliases to wire values, preserving unknown values.
func NormalizeServiceTier(value string) string {
	value = strings.TrimSpace(value)
	switch strings.ToLower(value) {
	case ServiceTierFast, ServiceTierFastAlias:
		return ServiceTierFast
	case ServiceTierUltrafast:
		return ServiceTierUltrafast
	default:
		return value
	}
}

// ServiceTierName returns the fallback display name for a tier.
func ServiceTierName(tier string) string {
	switch NormalizeServiceTier(tier) {
	case ServiceTierFast:
		return "Fast"
	case ServiceTierUltrafast:
		return "Ultrafast"
	default:
		return tier
	}
}

// ModelSpeedTiers merges catalog fields, preferring current metadata. Fast and
// Ultrafast come first; other tiers retain their catalog order.
func ModelSpeedTiers(model ModelInfo) []ModelServiceTier {
	var tiers []ModelServiceTier
	seen := make(map[string]bool)
	add := func(t ModelServiceTier) {
		t.ID = NormalizeServiceTier(t.ID)
		if t.ID == "" || seen[t.ID] {
			return
		}
		seen[t.ID] = true
		if strings.TrimSpace(t.Name) == "" {
			t.Name = ServiceTierName(t.ID)
		}
		tiers = append(tiers, t)
	}
	for _, t := range model.ServiceTiers {
		add(t)
	}
	for _, t := range model.AdditionalSpeedTiers {
		add(ModelServiceTier{ID: t})
	}
	slices.SortStableFunc(tiers, func(a, b ModelServiceTier) int { return speedTierRank(a.ID) - speedTierRank(b.ID) })
	return tiers
}

func speedTierRank(tier string) int {
	switch tier {
	case ServiceTierFast:
		return 0
	case ServiceTierUltrafast:
		return 1
	default:
		return 2
	}
}

// ModelSupportsSpeedTier reports whether either catalog field advertises a tier.
func ModelSupportsSpeedTier(model ModelInfo, requested string) bool {
	tier := NormalizeServiceTier(requested)
	return tier != "" && (slices.ContainsFunc(model.ServiceTiers, func(t ModelServiceTier) bool {
		return NormalizeServiceTier(t.ID) == tier
	}) || slices.ContainsFunc(model.AdditionalSpeedTiers, func(t string) bool {
		return NormalizeServiceTier(t) == tier
	}))
}

// ResolveModelServiceTier steps down the known speed tiers: Ultrafast, Fast,
// then standard. Other API tiers are not part of this ladder and pass through.
func ResolveModelServiceTier(model ModelInfo, requested string) string {
	tier := NormalizeServiceTier(requested)
	if tier == ServiceTierUltrafast && !ModelSupportsSpeedTier(model, tier) {
		tier = ServiceTierFast
	}
	if tier == ServiceTierFast && !ModelSupportsSpeedTier(model, tier) {
		return ""
	}
	return tier
}
