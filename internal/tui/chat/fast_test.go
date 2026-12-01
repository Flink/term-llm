package chat

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
)

func TestCanLoadModelMetadataByProviderType(t *testing.T) {
	cases := map[string]bool{
		"zen":         true,
		"opencode-go": true,
		"chatgpt":     true,
		"openai":      false,
	}
	for provider, want := range cases {
		m, _ := newEffortCmdTestModel(provider, "test-model")
		if got := m.canLoadModelMetadata(); got != want {
			t.Fatalf("canLoadModelMetadata(%q) = %v, want %v", provider, got, want)
		}
	}
}

func TestUltrafastCatalogCommandsAndToggle(t *testing.T) {
	m := newTestChatModel(true)
	m.providerKey = "chatgpt"
	m.fastMetadataLoaded = true
	m.modelMetadata = []core.ModelInfo{
		{ID: "sol", ReasoningEfforts: []string{"high"}, ServiceTiers: []core.ModelServiceTier{
			{ID: llm.ServiceTierFast, Description: "2x speed"}, {ID: llm.ServiceTierUltrafast, Description: "Lowest latency"},
		}},
		{ID: "astra", AdditionalSpeedTiers: []string{"fast"}},
	}
	m.modelName = "sol-high"
	for _, tc := range []struct{ query, name, desc string }{{"ul", "ultrafast", "Lowest latency"}, {"fast", "fast", "2x speed"}} {
		if got := m.filterSlashEntries(tc.query); !slices.ContainsFunc(got, func(entry Command) bool {
			return entry.Name == tc.name && entry.Description == tc.desc
		}) {
			t.Fatalf("completion for %q = %+v", tc.query, got)
		}
	}
	m.streaming = true
	for _, tc := range []struct{ command, tier string }{
		{"/fast", llm.ServiceTierFast}, {"/ultrafast", llm.ServiceTierUltrafast},
		{"/fast", llm.ServiceTierFast}, {"/ultrafast", llm.ServiceTierUltrafast}, {"/ultrafast", ""},
	} {
		m.setTextareaValue(tc.command)
		updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m = updated.(*Model)
		if tier, set := m.currentServiceTier(); tier != tc.tier || !set || len(m.pendingSteering) != 0 {
			t.Fatalf("%s: got tier %q, set=%v, want %q and explicit override without steering", tc.command, tier, set, tc.tier)
		}
		if tc.tier == llm.ServiceTierUltrafast && m.footerMessage != "Ultrafast mode enabled for the next request." {
			t.Fatalf("unexpected footer after selecting Ultrafast: %q", m.footerMessage)
		}
	}

	m.modelName = "astra"
	if slices.ContainsFunc(m.filterSlashEntries("ul"), func(entry Command) bool { return entry.Name == "ultrafast" }) {
		t.Fatal("unsupported model should not offer /ultrafast")
	}
	_, _ = m.ExecuteCommand("/ultrafast")
	if m.effectiveServiceTier() != "" || !strings.Contains(m.footerMessage, "not supported") {
		t.Fatalf("unsupported toggle changed tier or did not explain refusal: %q", m.footerMessage)
	}
}

func TestSpeedToggleClearsConfiguredDefaultBeforeDiscovery(t *testing.T) {
	for _, tier := range []string{llm.ServiceTierFast, llm.ServiceTierUltrafast} {
		m, _ := newEffortCmdTestModel("chatgpt", "sol")
		m.config.Providers["chatgpt"] = config.ProviderConfig{ServiceTier: tier}
		m.fastMetadataLoading = true
		_, _ = m.toggleServiceTier(tier)
		if got, explicit := m.currentServiceTier(); got != "" || !explicit || m.pendingSpeedToggle != "" {
			t.Errorf("%s default wasn't cleared before discovery: tier=%q explicit=%v pending=%q", tier, got, explicit, m.pendingSpeedToggle)
		}
		if want := core.ServiceTierName(tier) + " mode disabled."; m.footerMessage != want {
			t.Errorf("footer = %q, want %q", m.footerMessage, want)
		}
	}
}
