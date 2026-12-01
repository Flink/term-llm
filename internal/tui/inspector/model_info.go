package inspector

import (
	"charm.land/lipgloss/v2"
	"strings"

	"github.com/term-llm/term-llm/internal/inspect"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/session"
	"github.com/term-llm/term-llm/internal/ui"
)

func (r *ContentRenderer) modelLabel(info inspect.ModelInfo) string {
	label := info.Model
	if info.Effort != "" {
		label += " / " + info.Effort
	}
	if tier := ui.SpeedTierLabel(info.ServiceTier); tier != "" {
		theme := r.styles.Theme()
		color := theme.Warning
		if info.ServiceTier == core.ServiceTierUltrafast {
			color = theme.Spinner
		}
		label += " · " + lipgloss.NewStyle().Foreground(color).Render(tier)
	}
	return label
}

func (r *ContentRenderer) renderEventContent(msg session.Message) string {
	marker, ok := core.ParseModelSwapMarker(msg.ToLLMMessage())
	if !ok {
		return r.renderTextContent(msg)
	}
	change := inspect.ModelChangeForMarker(marker)
	label := func(info inspect.ModelInfo) string {
		model := strings.Trim(strings.TrimPrefix(info.Provider+":"+r.modelLabel(info), ":"), ":")
		if info.Agent != "" {
			return "@" + strings.TrimPrefix(info.Agent, "@") + " " + model
		}
		return model
	}
	from, to := label(change.From), label(change.To)
	text := "Model switch: " + from + " → " + to
	if change.Status == "failed" {
		return text + " — failed; restored " + from
	}
	if change.Strategy == "handover" && change.Status != "started" {
		text += " (handover)"
	}
	return text
}

func (r *ContentRenderer) applyModelInfo(info inspect.ModelInfo) {
	if info.Provider != "" {
		r.providerName = info.Provider
	}
	if info.Model != "" {
		r.modelName = r.modelLabel(info)
	}
}
