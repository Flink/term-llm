package chat

import "context"

// newSessionMCPSelection is the MCP selection stored for a session created in
// this chat: never overlay servers, and in --strict-mcp-config mode the
// pre-overlay baseline so later runs without the flag keep it.
func (m *Model) newSessionMCPSelection() string {
	if m.mcpManager.StrictConfig() {
		return m.strictMCPBaseline
	}
	return m.mcpManager.StripOverlaySelection(m.mcpStr)
}

// SetStrictMCPBaseline records the pre-overlay selection of a strict chat and
// corrects the stored selection of a session the constructor created.
func (m *Model) SetStrictMCPBaseline(selection string, createdSession bool) {
	if !m.mcpManager.StrictConfig() {
		return
	}
	m.strictMCPBaseline = selection
	if createdSession && m.sess != nil && m.sess.MCP != selection {
		m.storeSessionMCP(selection)
	}
}

func (m *Model) persistMCPSelection() {
	if m.sess != nil && !m.mcpManager.StrictConfig() {
		m.storeSessionMCP(m.mcpManager.StripOverlaySelection(m.mcpStr))
	}
}

func (m *Model) storeSessionMCP(selection string) {
	m.sess.MCP = selection
	if m.store != nil {
		_ = m.store.Update(context.Background(), m.sess)
	}
}
