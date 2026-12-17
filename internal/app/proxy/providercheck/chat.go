package providercheck

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/term-llm/term-llm/internal/providerspec"
	"github.com/term-llm/term-llm/internal/proxyprofile"
)

// KindChat is a one-message chat completion used when a catalog is unavailable.
const KindChat = "chat"

const chatPrompt = "Say 1"

// ChatFallback returns a chat-completions probe for an OpenAI-compatible
// route whose model catalog test failed in a way a real request might not.
// Some compatible gateways deny or omit GET /models but serve completions,
// so the configured client model is asked for a one-token reply instead.
func ChatFallback(catalogProbe Probe, client *proxyprofile.ClientProviderConfig, catalog Result) (Probe, bool) {
	profile := catalogProbe.profile
	if catalogProbe.Kind != KindModels || !chatFallbackProfile(profile, client) || !catalogInconclusive(catalog) {
		return Probe{}, false
	}
	model := clientTestModel(client)
	if model == "" {
		return Probe{}, false
	}
	return Probe{Method: http.MethodPost, Path: "chat/completions", Kind: KindChat, model: model, profile: profile}, true
}

// Model is the model a chat probe asks.
func (p Probe) Model() string { return p.model }

// MergeChatFallback reports the chat probe as the outcome, noting why the
// catalog could not be used.
func MergeChatFallback(catalog, chat Result, model string) Result {
	why := fmt.Sprintf("model list unavailable (HTTP %d)", catalog.Status)
	if catalog.Status == http.StatusOK {
		why = "model list unrecognized"
	}
	if chat.OK {
		chat.Message = fmt.Sprintf("Connected — %s answered a test prompt; %s", model, why)
		return chat
	}
	if chat.Message != "" {
		chat.Message = fmt.Sprintf("%s — test prompt to %s after %s", chat.Message, model, why)
	}
	return chat
}

func chatFallbackProfile(profile string, client *proxyprofile.ClientProviderConfig) bool {
	if profile != "openai-compatible" && profile != "vllm" {
		return false
	}
	if client == nil {
		return false
	}
	switch client.Type {
	case "", providerspec.TypeOpenAICompat, providerspec.TypeVLLM:
		return true
	}
	return false
}

// catalogInconclusive is true for upstream replies that don't establish
// whether inference works: a denied, missing or unsupported catalog, or a
// catalog body in an unrecognized shape. Rate limits, server errors, refreshed
// sessions and transport failures are reported as they are.
func catalogInconclusive(r Result) bool {
	if r.OK || r.Local || r.Refreshed {
		return false
	}
	if r.Status == http.StatusOK {
		return true
	}
	return r.Status >= 400 && r.Status < 500 && r.Status != http.StatusTooManyRequests
}

// clientTestModel picks the model a client would use by default: the
// configured model (resolving an alias), else the first listed model.
func clientTestModel(c *proxyprofile.ClientProviderConfig) string {
	model := strings.TrimSpace(c.Model)
	for _, entry := range c.Models {
		if model != "" && strings.TrimSpace(entry.Alias) == model && strings.TrimSpace(entry.ID) != "" {
			return strings.TrimSpace(entry.ID)
		}
	}
	if model != "" {
		return model
	}
	for _, entry := range c.Models {
		if id := strings.TrimSpace(entry.ID); id != "" {
			return id
		}
	}
	for _, id := range c.AllowedModels {
		if id = strings.TrimSpace(id); id != "" {
			return id
		}
	}
	return ""
}

func prepareChatOp(op preparedOp, p Probe) (preparedOp, string) {
	model := strings.TrimSpace(p.model)
	if model == "" || len(model) > 256 || hasDisallowedControl(model, false) {
		return preparedOp{}, "No usable model is configured for a test prompt"
	}
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	body, err := json.Marshal(struct {
		Model    string    `json:"model"`
		Messages []message `json:"messages"`
		Stream   bool      `json:"stream"`
	}{model, []message{{"user", chatPrompt}}, false})
	if err != nil {
		return preparedOp{}, "Could not build the test request"
	}
	op.body = body
	// Any successful completion proves the route, credentials and model.
	op.parse = func(res *Result, _ []byte) { res.OK, res.Message = true, "Connected — model answered a test prompt" }
	return op, ""
}
