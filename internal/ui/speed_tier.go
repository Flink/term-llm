package ui

import (
	"strings"

	"github.com/term-llm/term-llm/internal/llm/core"
)

// SpeedTierLabel is the short speed indicator shared by chat and its inspector.
func SpeedTierLabel(tier string) string {
	switch core.NormalizeServiceTier(tier) {
	case core.ServiceTierFast, core.ServiceTierUltrafast:
		return strings.ToLower(core.ServiceTierName(tier))
	default:
		return ""
	}
}
