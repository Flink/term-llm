package providercheck

import (
	"net/http"
	"testing"

	"github.com/term-llm/term-llm/internal/providerspec"
	"github.com/term-llm/term-llm/internal/proxyprofile"
)

func TestChatFallbackEligibility(t *testing.T) {
	compat, _ := ForProfile("openai-compatible")
	openai, _ := ForProfile("openai")
	denied := Result{Status: http.StatusForbidden}
	cfg := &proxyprofile.ClientProviderConfig{Model: "m1"}
	cases := []struct {
		name    string
		probe   Probe
		client  *proxyprofile.ClientProviderConfig
		catalog Result
		model   string
	}{
		{"denied catalog", compat, cfg, denied, "m1"},
		{"missing catalog", compat, cfg, Result{Status: http.StatusNotFound}, "m1"},
		{"unrecognized catalog", compat, cfg, Result{Status: http.StatusOK}, "m1"},
		{"alias resolves to id", compat, &proxyprofile.ClientProviderConfig{Model: "fast", Models: []proxyprofile.ClientModelEntry{{ID: "slow"}, {ID: "real", Alias: "fast"}}}, denied, "real"},
		{"first listed model", compat, &proxyprofile.ClientProviderConfig{Models: []proxyprofile.ClientModelEntry{{Alias: "x"}, {ID: "listed"}}}, denied, "listed"},
		{"allowed model", compat, &proxyprofile.ClientProviderConfig{AllowedModels: []string{"allowed"}}, denied, "allowed"},
		{"vllm type", compat, &proxyprofile.ClientProviderConfig{Type: providerspec.TypeVLLM, Model: "m1"}, denied, "m1"},
		{"no model", compat, &proxyprofile.ClientProviderConfig{}, denied, ""},
		{"no client config", compat, nil, denied, ""},
		{"responses client type", compat, &proxyprofile.ClientProviderConfig{Type: providerspec.TypeOpenAI, Model: "m1"}, denied, ""},
		{"other profile", openai, cfg, denied, ""},
		{"catalog ok", compat, cfg, Result{OK: true, Status: http.StatusOK}, ""},
		{"rate limited", compat, cfg, Result{Status: http.StatusTooManyRequests}, ""},
		{"server error", compat, cfg, Result{Status: http.StatusBadGateway}, ""},
		{"refreshed session", compat, cfg, Result{Status: http.StatusUnauthorized, Refreshed: true}, ""},
		{"transport error", compat, cfg, Result{}, ""},
		{"local refusal", compat, cfg, Result{Local: true, Status: http.StatusForbidden}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe, ok := ChatFallback(tc.probe, tc.client, tc.catalog)
			if ok != (tc.model != "") || probe.Model() != tc.model {
				t.Fatalf("ChatFallback = %+v, %v; want model %q", probe, ok, tc.model)
			}
			if ok && (probe.Method != http.MethodPost || probe.Path != "chat/completions" || probe.Kind != KindChat) {
				t.Fatalf("probe %+v", probe)
			}
		})
	}
}

func TestMergeChatFallbackMessages(t *testing.T) {
	ok := MergeChatFallback(Result{Status: http.StatusForbidden}, Result{OK: true, Status: 200, Message: "x"}, "m1")
	if !ok.OK || ok.Message != "Connected — m1 answered a test prompt; model list unavailable (HTTP 403)" {
		t.Fatalf("success: %+v", ok)
	}
	failed := MergeChatFallback(Result{Status: http.StatusOK}, Result{Status: 400, Message: "Unexpected upstream response (HTTP 400)"}, "m1")
	if failed.OK || failed.Status != 400 || failed.Message != "Unexpected upstream response (HTTP 400) — test prompt to m1 after model list unrecognized" {
		t.Fatalf("failure: %+v", failed)
	}
}
