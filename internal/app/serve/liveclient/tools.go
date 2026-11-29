package liveclient

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/llm/core"
)

const (
	ToolsLimitBytes             = 512 << 10
	ToolsMax                    = 128
	DelegationFailureLimitBytes = 1 << 10
)

// toolNamePattern is the function name alphabet providers accept.
var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// StartClientTools validates the page tools a start request declares. They
// exist for the host to offer and the client to run, so a client-mode call, whose
// delegations never become host turns, has nowhere to use them.
func StartClientTools(mode string, raw []json.RawMessage) ([]json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if mode == "client" {
		return nil, errors.New(`client_tools is only accepted with "delegation_mode":"server"`)
	}
	return ToolDefinitions(raw)
}

// ToolDefinitions validates one declared page tool set: Responses
// function definitions with provider-safe, unique names. Definitions are kept
// verbatim, because the host forwards them exactly as a chat turn's own tools
// are forwarded.
func ToolDefinitions(raw []json.RawMessage) ([]json.RawMessage, error) {
	if len(raw) > ToolsMax {
		return nil, fmt.Errorf("client_tools may declare at most %d tools", ToolsMax)
	}
	size := 0
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		if size += len(item); size > ToolsLimitBytes {
			return nil, fmt.Errorf("client_tools must be at most %d bytes", ToolsLimitBytes)
		}
		name, err := toolDefinitionName(item)
		if err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, fmt.Errorf("client_tools declares %q more than once", name)
		}
		seen[name] = true
	}
	return raw, nil
}

// toolDefinitionName returns the function name one declared tool offers.
func toolDefinitionName(item json.RawMessage) (string, error) {
	var generic map[string]json.RawMessage
	if err := json.Unmarshal(item, &generic); err != nil || generic == nil {
		return "", errors.New("client_tools entries must be function tool objects")
	}
	if strings.ToLower(strings.TrimSpace(wire.JSONStringValue(generic["type"]))) != "function" {
		return "", errors.New(`client_tools entries must have "type":"function"`)
	}
	spec, ok := core.ParseClientFunctionTool(generic)
	if !ok || !toolNamePattern.MatchString(spec.Name) {
		return "", errors.New("client_tools names must be 1-64 letters, digits, underscores, or hyphens")
	}
	return spec.Name, nil
}

// ToolNames returns the function names a validated tool set offers.
func ToolNames(tools []json.RawMessage) map[string]bool {
	names := make(map[string]bool, len(tools))
	for _, item := range tools {
		if name, err := toolDefinitionName(item); err == nil {
			names[name] = true
		}
	}
	return names
}

// ToolCall is one page tool call a delegated run stopped on, as the
// client receives it.
type ToolCall struct {
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolResult is the client's answer to one round: an output for every
// call, in call order, or the reason it produced none.
type ToolResult struct {
	Outputs []string
	Error   string
}

// Digest identifies a result for replay comparison, so an answered round keeps
// 32 bytes rather than every output it carried. Each field is length-prefixed,
// so no two different results share a digest input.
func (r ToolResult) Digest() [sha256.Size]byte {
	return core.ClientToolResultDigest(r.Error, r.Outputs)
}

// ToolResultRequest is one round of page tool results from the client:
// an output for every requested call, or the reason there are none.
type ToolResultRequest struct {
	Outputs []ToolCallOutput `json:"outputs"`
	Error   string           `json:"error"`
}

type ToolCallOutput struct {
	CallID string  `json:"call_id"`
	Output *string `json:"output"`
}

// DecodeBody decodes one bounded JSON body, answering 413 or 400
// itself, and reports whether the caller may continue.
func DecodeBody(w http.ResponseWriter, r *http.Request, limit int64, tooLarge string, into any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(into)
	if err == nil {
		return true
	}
	var overflow *http.MaxBytesError
	if errors.As(err, &overflow) {
		wire.WriteOpenAIError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", tooLarge)
		return false
	}
	wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid request body: "+err.Error())
	return false
}

// ValidateToolResult validates one round's result against the calls it
// answers. Outputs are kept verbatim — a tool's output is data, and an empty one
// is a legitimate answer — and aligned to call order, so a replay that lists
// them in another order is still the same answer.
func ValidateToolResult(request ToolResultRequest, calls []ToolCall) (ToolResult, error) {
	failure := strings.TrimSpace(request.Error)
	switch {
	case failure != "" && len(request.Outputs) > 0, failure == "" && len(request.Outputs) == 0:
		return ToolResult{}, errors.New("provide exactly one of outputs or error")
	case failure != "":
		// Published verbatim as the delegation's failure text, so it is capped
		// like a delegation result's error.
		if len(failure) > DelegationFailureLimitBytes {
			failure = strings.ToValidUTF8(failure[:DelegationFailureLimitBytes], "") + "…"
		}
		return ToolResult{Error: failure}, nil
	}
	byID := make(map[string]string, len(request.Outputs))
	for _, output := range request.Outputs {
		id := strings.TrimSpace(output.CallID)
		if _, duplicate := byID[id]; duplicate || id == "" || output.Output == nil {
			return ToolResult{}, errors.New("each output needs a distinct call_id and an output")
		}
		byID[id] = *output.Output
	}
	if len(byID) != len(calls) {
		return ToolResult{}, errors.New("outputs must answer exactly the requested calls")
	}
	outputs := make([]string, len(calls))
	for i, call := range calls {
		output, ok := byID[call.CallID]
		if !ok {
			return ToolResult{}, errors.New("outputs must answer exactly the requested calls")
		}
		outputs[i] = output
	}
	return ToolResult{Outputs: outputs}, nil
}
