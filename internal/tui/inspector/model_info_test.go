package inspector

import (
	"charm.land/lipgloss/v2"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/inspect"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/session"
	"github.com/term-llm/term-llm/internal/ui"
)

func TestInspectorModelSpeedTiers(t *testing.T) {
	styles := ui.DefaultStyles()
	event := core.ModelSwapEventMessage(core.ModelSwapMarker{
		FromProvider: "chatgpt", FromModel: "gpt-6.2-sol-high-fast",
		ToProvider: "chatgpt", ToModel: "gpt-6.2-sol-high-ultrafast",
	})
	msg := session.NewMessage("test", event, 0)
	m := NewWithConfig([]session.Message{*msg}, 135, 20, styles, nil, &Config{
		ModelInfo: inspect.ModelInfo{Provider: "chatgpt", Model: "gpt-6.2-sol", Effort: "high", ServiceTier: core.ServiceTierUltrafast},
	})
	view := m.View().Content
	fast := lipgloss.NewStyle().Foreground(styles.Theme().Warning).Render("fast")
	ultrafast := lipgloss.NewStyle().Foreground(styles.Theme().Spinner).Render("ultrafast")
	for _, want := range []string{"Provider: ", "chatgpt", "gpt-6.2-sol / high · " + ultrafast,
		"Model switch: chatgpt:gpt-6.2-sol / high · " + fast, "→ chatgpt:gpt-6.2-sol / high · " + ultrafast} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in %q", want, view)
		}
	}
}
