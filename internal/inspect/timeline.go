package inspect

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/llm/engine"
	"github.com/term-llm/term-llm/internal/session"
)

func normalizeModelInfo(info ModelInfo) ModelInfo {
	info.Provider = inspectProvider(info.Provider)
	base, effort, tier := llm.SplitStoredSpeedModel(info.Provider, info.Model)
	if tier == "" {
		base, effort = llm.BaseModelAndEffortForProvider(info.Provider, base)
	}
	info.ServiceTier = speedTier(tier)
	info.Model = base
	if info.Effort == "" {
		info.Effort = effort
	}
	return info
}

func inspectProvider(provider string) string {
	// Old rows sometimes have only the UI label, which embeds the raw model.
	if strings.HasPrefix(provider, "ChatGPT (") && strings.HasSuffix(provider, ")") {
		return "chatgpt"
	}
	return provider
}

func speedTier(tier string) string {
	switch tier = core.NormalizeServiceTier(tier); tier {
	case core.ServiceTierFast, core.ServiceTierUltrafast:
		return tier
	default:
		return ""
	}
}

// SessionModel reports the last observed main-model request. In legacy rows,
// use only the model selection and effort evidence already in the metadata.
func SessionModel(meta *session.Session) ModelInfo {
	if meta == nil {
		return ModelInfo{}
	}
	provider := meta.ProviderKey
	if provider == "" {
		provider = inspectProvider(meta.Provider)
	}
	if selection := meta.LastModelSelection; selection != nil {
		return ModelInfo{Provider: provider, Model: selection.Model, Effort: selection.Effort, ServiceTier: speedTier(selection.ServiceTier), ReasoningMode: meta.ReasoningMode, Agent: meta.Agent}
	}
	return modelInfo(provider, meta.Model, meta.ReasoningEffort, meta.ReasoningMode, meta.Agent)
}

func modelInfo(provider, model, effort, mode, agent string) ModelInfo {
	return normalizeModelInfo(ModelInfo{Provider: provider, Model: model, Effort: effort, ReasoningMode: mode, Agent: agent})
}

// ModelChangeForMarker projects both endpoints without borrowing current settings.
func ModelChangeForMarker(marker core.ModelSwapMarker) *ModelChange {
	return &ModelChange{
		From:     modelInfo(marker.FromProvider, marker.FromModel, marker.FromEffort, "", marker.FromAgent),
		To:       modelInfo(marker.ToProvider, marker.ToModel, marker.ToEffort, "", marker.ToAgent),
		Strategy: marker.Strategy, Status: marker.Status,
	}
}

// Legacy rows may contain only display text. Never fall back when structured
// parts exist: those may consist solely of excluded provider protocol data.
func messageParts(msg session.Message) []core.Part {
	if len(msg.Parts) == 0 && msg.TextContent != "" {
		return []core.Part{{Type: core.PartText, Text: msg.TextContent}}
	}
	return msg.Parts
}

func (d *Document) setInitialModel(messages []session.Message) {
	for _, msg := range messages {
		if marker, ok := core.ParseModelSwapMarker(core.Message{Role: msg.Role, Parts: messageParts(msg)}); ok {
			d.Header.InitialModel = ModelChangeForMarker(marker).From
			return
		}
	}
}

func projectTimelineText(msg session.Message, prefix string, index int, text string, block Block, body string) (Block, string) {
	if marker, ok := core.ParseModelSwapMarker(core.Message{Role: msg.Role, Parts: []core.Part{{Type: core.PartText, Text: text}}}); ok {
		block = blockForMessage(msg, prefix, index, "model_change")
		block.ModelChange = ModelChangeForMarker(marker)
		block.Title = core.FormatModelSwapMarker(marker)
		return block, block.Title
	}
	if msg.Role == core.RoleUser {
		if source, target, document, ok := engine.ParseHandoverDocument(text); ok {
			block = blockForMessage(msg, prefix, index, "handover_document")
			block.Handover = &Handover{Source: source, Target: target}
			block.Title = fmt.Sprintf("Handover @%s → @%s", source, target)
			return block, document
		}
	}
	return block, body
}

func (d *Document) markHandoverAcknowledgement(previous, current session.Message, start int) {
	if previous.Role != core.RoleUser || current.Role != core.RoleAssistant {
		return
	}
	parts := messageParts(previous)
	if len(parts) == 0 {
		return
	}
	source, _, _, ok := engine.ParseHandoverDocument(parts[len(parts)-1].Text)
	if !ok {
		return
	}
	// Match the source as well as the format; an ordinary later model reply is
	// never labelled synthetic just because it happens to use the same wording.
	ack := engine.ReconstructHandoverHistory("", "", source, "")[1].Parts[0].Text
	for i := start; i < len(d.Blocks); i++ {
		block := &d.Blocks[i]
		body := d.bodies[block.ID]
		if block.Kind == "assistant_text" && engine.IsHandoverAcknowledgement(body.Text) && body.Text == ack {
			block.Synthetic = true
			block.Title = "Synthetic acknowledgement"
		}
	}
}

// LoadSessionModel refreshes the model evidence that streamed turns may have
// recorded independently of the host's in-memory session metadata.
func LoadSessionModel(store session.Store, active *session.Session, fallback session.Session, selectedTier string) ModelInfo {
	if store == nil || active == nil {
		info := SessionModel(&fallback)
		if tier := speedTier(selectedTier); tier != "" {
			info.ServiceTier = tier
		}
		return info
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if stored, err := store.Get(ctx, active.ID); err == nil && stored != nil {
		return SessionModel(stored)
	}
	return SessionModel(active)
}
