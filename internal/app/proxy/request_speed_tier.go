package proxy

import "github.com/term-llm/term-llm/internal/app/proxy/usagetap"

const (
	speedTierRequested = "requested"
	speedTierReported  = "reported"
)

// Route revisions are not archived. Freeze only which side can attest the tier
// at dispatch; do not persist a display value or reinterpret old route names.
func requestSpeedTierBasis(usage *ObservedUsage, route Route) string {
	if usage == nil || (usage.Protocol != usagetap.Responses && usage.Protocol != usagetap.ChatCompletions) {
		return ""
	}
	if usesRequestedChatGPTTier(route) {
		return speedTierRequested
	}
	return speedTierReported
}

func requestSpeedTier(rec *Record) (tier, source string) {
	if rec.Usage == nil {
		return "", ""
	}
	u := rec.Usage.Usage
	if u.Ambiguous || u.Turns != 1 || (u.Source != usagetap.Reported && u.Source != usagetap.Partial) {
		return "", ""
	}
	switch rec.SpeedTierBasis {
	case speedTierRequested:
		tier, _ = observedResponsesRequestTier(rec)
	case speedTierReported:
		tier = u.Tier
	default:
		return "", "" // Legacy rows have no historical route evidence.
	}
	if !isOpenAISpeedTier(tier) {
		return "", ""
	}
	return canonicalOpenAITier(tier), rec.SpeedTierBasis
}

type requestView struct {
	Record
	SpeedTier       string `json:"speed_tier,omitempty"`
	SpeedTierSource string `json:"speed_tier_source,omitempty"`
}

func requestViews(records []Record) []requestView {
	views := make([]requestView, len(records))
	for i, rec := range records {
		tier, source := requestSpeedTier(&rec)
		rec.SpeedTierBasis = "" // Keep the storage-only evidence out of the API.
		views[i] = requestView{Record: rec, SpeedTier: tier, SpeedTierSource: source}
	}
	return views
}
