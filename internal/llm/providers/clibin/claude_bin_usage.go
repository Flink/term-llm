package clibin

import (
	"encoding/json"
	"strings"

	"github.com/term-llm/term-llm/internal/llm/core"
)

// claudeUsageMeter reports each top-level model call's usage when that call
// ends, instead of once after Claude Code's whole tool loop.
//
// Claude Code forwards the API stream events: message_start carries the prompt
// counters, message_delta the final output count, and message_stop ends the
// call. Its assistant lines repeat message_start's usage for every content
// block, so their output count is a placeholder; they are the source only when
// a CLI sends no stream events. A message ID is counted once: a repeat reports
// only what grew.
//
// These readings are only checkpoints. The terminal result remains the
// authoritative aggregate usage event for the provider's whole turn.
type claudeUsageMeter struct {
	open     bool // a message_start awaits its message_stop
	openID   string
	current  core.Usage            // usage of the open call
	reported map[string]core.Usage // usage already sent, by message ID
}

type claudeUsageMessage struct {
	ID    string                `json:"id"`
	Model string                `json:"model"`
	Usage *claudeAssistantUsage `json:"usage"`
}

type claudeUsageLine struct {
	Type            string              `json:"type"`
	ParentToolUseID string              `json:"parent_tool_use_id"`
	AbandonedBlocks *struct{}           `json:"abandonedBlocks"`
	Message         *claudeUsageMessage `json:"message"` // assistant line
	Event           struct {
		Type    string                `json:"type"`
		Message *claudeUsageMessage   `json:"message"` // message_start
		Usage   *claudeAssistantUsage `json:"usage"`   // message_delta
	} `json:"event"`
}

func (u claudeAssistantUsage) usage() core.Usage {
	return core.Usage{
		InputTokens:       u.InputTokens,
		OutputTokens:      u.OutputTokens,
		CachedInputTokens: u.CacheReadInputTokens,
		CacheWriteTokens:  u.CacheCreationInputTokens,
	}
}

// observe returns the usage of the model call that line completes, if any.
func (m *claudeUsageMeter) observe(line string) *core.Usage {
	// Nearly every line is a text delta; skip those without decoding them.
	if !strings.Contains(line, `"usage"`) && !strings.Contains(line, "message_stop") {
		return nil
	}
	var msg claudeUsageLine
	// Subagent (sidechain) calls are not part of this conversation's stream.
	if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.ParentToolUseID != "" {
		return nil
	}
	if msg.Type == "assistant" {
		return m.observeAssistant(msg.Message)
	}
	if msg.Type != "stream_event" {
		return nil
	}
	switch msg.Event.Type {
	case "message_start":
		m.open, m.openID, m.current = false, "", core.Usage{}
		if start := msg.Event.Message; start != nil && start.Usage != nil && start.Model != "<synthetic>" {
			m.open, m.openID, m.current = true, start.ID, start.Usage.usage()
		}
	case "message_delta":
		if m.open && msg.Event.Usage != nil {
			m.current = mergeClaudeUsage(m.current, msg.Event.Usage.usage())
		}
	case "message_stop":
		// Claude Code closes a response that was cut off with a synthetic stop
		// and asks again. Leave whatever it counted for that to the result.
		finished := m.open && msg.AbandonedBlocks == nil
		id, usage := m.openID, m.current
		m.open, m.openID, m.current = false, "", core.Usage{}
		if finished && id != "" {
			return m.report(id, usage)
		}
	}
	return nil
}

func (m *claudeUsageMeter) observeAssistant(message *claudeUsageMessage) *core.Usage {
	if message == nil || message.Usage == nil || message.ID == "" || message.Model == "<synthetic>" {
		return nil
	}
	if m.open && message.ID == m.openID {
		return nil // Reported at message_stop, with its final output count.
	}
	return m.report(message.ID, message.Usage.usage())
}

func (m *claudeUsageMeter) report(id string, usage core.Usage) *core.Usage {
	before := m.reported[id]
	grown := usageBeyond(usage, before)
	if grown.BillableCountersZero() {
		return nil
	}
	if m.reported == nil {
		m.reported = make(map[string]core.Usage)
	}
	before.Add(grown)
	m.reported[id] = before
	return &grown
}

// usageBeyond is the part of usage that counted does not already cover.
func usageBeyond(usage, counted core.Usage) core.Usage {
	return core.Usage{
		InputTokens:       max(0, usage.InputTokens-counted.InputTokens),
		OutputTokens:      max(0, usage.OutputTokens-counted.OutputTokens),
		CachedInputTokens: max(0, usage.CachedInputTokens-counted.CachedInputTokens),
		CacheWriteTokens:  max(0, usage.CacheWriteTokens-counted.CacheWriteTokens),
	}
}

// mergeClaudeUsage applies a message_delta the way Claude Code does: a positive
// counter replaces the one from message_start.
func mergeClaudeUsage(current, update core.Usage) core.Usage {
	for _, counter := range []struct {
		current *int
		update  int
	}{
		{&current.InputTokens, update.InputTokens},
		{&current.OutputTokens, update.OutputTokens},
		{&current.CachedInputTokens, update.CachedInputTokens},
		{&current.CacheWriteTokens, update.CacheWriteTokens},
	} {
		if counter.update > 0 {
			*counter.current = counter.update
		}
	}
	return current
}
