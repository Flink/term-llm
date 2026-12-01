package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
	rp "github.com/term-llm/term-llm/internal/llm/providers/responsesproviders"
	"github.com/term-llm/term-llm/internal/terminaltext"
)

type serviceTierOverride struct {
	tier string
	set  bool // Explicit standard is distinct from inheriting the provider default.
}

func (m *Model) providerType() config.ProviderType {
	if m == nil {
		return ""
	}
	providerKey := strings.TrimSpace(m.providerKey)
	if m.config != nil {
		if pc, ok := m.config.Providers[providerKey]; ok {
			return config.InferProviderType(providerKey, pc.Type)
		}
	}
	return config.InferProviderType(providerKey, "")
}

func (m *Model) isChatGPTProvider() bool {
	return m != nil && m.providerType() == config.ProviderTypeChatGPT
}

func (m *Model) supportsServiceTierToggle() bool {
	switch m.providerType() {
	case config.ProviderTypeChatGPT, config.ProviderTypeOpenAI, config.ProviderTypeCursorBin:
		return true
	default:
		return false
	}
}

func (m *Model) canLoadModelMetadata() bool {
	switch m.providerType() {
	case config.ProviderTypeChatGPT, config.ProviderTypeOpenCodeGo, config.ProviderTypeZen:
		return true
	case config.ProviderTypeGrok, config.ProviderTypeCopilot:
		return llm.UsesDelegatedModelCatalog(m.config, m.providerKey)
	default:
		return false
	}
}

func (m *Model) speedModel() (core.ModelInfo, string, bool) {
	if !m.isChatGPTProvider() || !m.fastMetadataLoaded {
		return core.ModelInfo{}, "", false
	}
	model, tier := rp.ChatGPTCatalogModelServiceTier(m.modelMetadata, m.modelName)
	base, _, _, _ := rp.SplitCatalogModelEffort(m.modelMetadata, model)
	for _, info := range m.modelMetadata {
		if info.ID == base {
			return info, tier, true
		}
	}
	return core.ModelInfo{}, "", false
}

func (m *Model) effectiveServiceTier() string {
	if !m.supportsServiceTierToggle() {
		return ""
	}
	info, suffixTier, found := m.speedModel()
	tier := m.speedOverride.tier
	if !m.speedOverride.set {
		tier = suffixTier
		if tier == "" && m.config != nil {
			tier = llm.NormalizeServiceTier(m.config.Providers[strings.TrimSpace(m.providerKey)].ServiceTier)
		}
	}
	if found {
		return llm.ResolveModelServiceTier(info, tier)
	}
	return tier
}

func (m *Model) currentServiceTier() (string, bool) {
	if m == nil || !m.speedOverride.set {
		// An omitted tier lets the provider select its own default or suffix.
		return "", false
	}
	return m.effectiveServiceTier(), true
}

func (m *Model) loadModelMetadataCmd() tea.Cmd {
	if m == nil || !m.canLoadModelMetadata() || m.provider == nil {
		return nil
	}
	m.fastMetadataLoading = true
	provider, key := m.provider, m.providerKey
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if lister, ok := provider.(interface {
			ListModelsWithFreshness(context.Context) ([]core.ModelInfo, bool, error)
		}); ok {
			models, fresh, err := lister.ListModelsWithFreshness(ctx)
			return chatGPTModelsLoadedMsg{providerKey: key, models: models, fresh: fresh, err: err}
		}
		lister, ok := provider.(interface {
			ListModels(context.Context) ([]core.ModelInfo, error)
		})
		if !ok {
			return chatGPTModelsLoadedMsg{providerKey: key, err: fmt.Errorf("provider does not expose model metadata")}
		}
		models, err := lister.ListModels(ctx)
		return chatGPTModelsLoadedMsg{providerKey: key, models: models, fresh: true, err: err}
	}
}

func (m *Model) applyChatGPTModelsLoaded(msg chatGPTModelsLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.providerKey != m.providerKey {
		return m, nil
	}
	m.fastMetadataLoading = false
	pending := m.pendingSpeedToggle
	m.pendingSpeedToggle = ""
	if msg.err != nil {
		if pending != "" {
			return m.showFooterError(fmt.Sprintf("Could not load model metadata: %v", msg.err))
		}
		return m, nil
	}
	m.modelMetadata = msg.models
	m.invalidateModelMentionCatalog()
	m.fastMetadataLoaded = true
	m.fastMetadataStale = !msg.fresh
	if pending != "" {
		return m.toggleServiceTier(pending)
	}
	return m, nil
}

func (m *Model) cmdServiceTier(tier string) (tea.Model, tea.Cmd) {
	m.setTextareaValue("")
	return m.toggleServiceTier(tier)
}

// toggleServiceTier also resolves deferred metadata loads without clearing a new draft.
func (m *Model) toggleServiceTier(tier string) (tea.Model, tea.Cmd) {
	if !m.supportsServiceTierToggle() || (tier == llm.ServiceTierUltrafast && !m.isChatGPTProvider()) {
		return m.unsupportedSpeed(tier)
	}
	if m.effectiveServiceTier() == tier {
		// A configured speed default can be cleared before discovery.
		return m.setServiceTier(tier, false)
	}
	if m.isChatGPTProvider() && !m.fastMetadataLoaded {
		return m.waitForSpeedMetadata(tier)
	}
	if m.isChatGPTProvider() {
		info, _, _ := m.speedModel()
		if !core.ModelSupportsSpeedTier(info, tier) {
			return m.unsupportedSpeed(tier)
		}
	}
	// OpenAI and Cursor retain their Fast toggle without catalog metadata.
	return m.setServiceTier(tier, true)
}

func (m *Model) unsupportedSpeed(tier string) (tea.Model, tea.Cmd) {
	return m.showFooterError(fmt.Sprintf("%s mode is not supported for %s:%s.", core.ServiceTierName(tier), m.providerKey, m.modelName))
}

func (m *Model) waitForSpeedMetadata(tier string) (tea.Model, tea.Cmd) {
	m.pendingSpeedToggle = tier
	if m.fastMetadataLoading {
		return m.showFooterMuted("Loading model metadata…")
	}
	if cmd := m.loadModelMetadataCmd(); cmd != nil {
		return m.showFooterMutedWithCmd("Loading model metadata…", cmd)
	}
	m.pendingSpeedToggle = ""
	return m.showFooterError("Could not load model metadata; speed support unknown.")
}

func (m *Model) setServiceTier(tier string, enabled bool) (tea.Model, tea.Cmd) {
	m.speedOverride = serviceTierOverride{set: true}
	if enabled {
		m.speedOverride.tier = tier
	}
	// The active loop already snapshotted its request before the toggle.
	if m.streaming && m.engine != nil {
		m.engine.QueueRequestServiceTier(m.speedOverride.tier)
	}
	if enabled {
		return m.showFooterSuccess(m.speedToggleMessage(tier, "enabled"))
	}
	return m.showFooterMuted(m.speedToggleMessage(tier, "disabled"))
}

func (m *Model) speedToggleMessage(tier, state string) string {
	name := core.ServiceTierName(tier) + " mode"
	if m.streaming {
		return fmt.Sprintf("%s %s for the next request.", name, state)
	}
	return fmt.Sprintf("%s %s.", name, state)
}

func (m *Model) availableBuiltInCommands() []Command {
	info, _, _ := m.speedModel()
	tiers := llm.ModelSpeedTiers(info)
	var entries []Command
	for _, cmd := range AllCommands() {
		if cmd.Name == "fast" || cmd.Name == "ultrafast" {
			id := llm.NormalizeServiceTier(cmd.Name)
			if cmd.Name == "ultrafast" && !core.ModelSupportsSpeedTier(info, id) {
				continue
			}
			for _, tier := range tiers {
				if tier.ID == id && tier.Description != "" {
					cmd.Description = terminaltext.SanitizeSingleLine(tier.Description)
				}
			}
		}
		entries = append(entries, cmd)
	}
	return entries
}
