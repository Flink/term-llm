package chat

import (
	"github.com/term-llm/term-llm/internal/inspect"
	"github.com/term-llm/term-llm/internal/session"
)

func (m *Model) inspectedModel() inspect.ModelInfo {
	return inspect.LoadSessionModel(m.store, m.sess, session.Session{Provider: m.providerName, ProviderKey: m.providerKey, Model: m.modelName}, m.effectiveServiceTier())
}
