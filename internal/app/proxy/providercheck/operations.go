package providercheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/term-llm/term-llm/internal/app/proxy/nativeusage"
	"github.com/term-llm/term-llm/internal/classify"
	"github.com/term-llm/term-llm/internal/classify/cloudflare"
	"github.com/term-llm/term-llm/internal/classify/openai"
	"github.com/term-llm/term-llm/internal/classify/typesafe"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/search"
)

const (
	defaultSearchQuery   = "Go programming language"
	defaultClassifyInput = "My invoice is incorrect"
	defaultEmbedInput    = "hello"

	searchMaxResults    = 1
	maxInputBytes       = 1024
	maxSearchInputRunes = 256
	maxTextInputRunes   = 1024

	classifyQuestionID = "category"
	choiceBilling      = "Billing"
	choiceTechnical    = "Technical"
)

type preparedOp struct {
	kind   string
	method string
	path   string
	query  string
	header http.Header
	body   []byte
	parse  func(*Result, []byte)
}

func prepareOperation(p Probe) (preparedOp, string) {
	kind := p.Kind
	if kind == "" {
		kind = KindModels
	}
	method := p.Method
	if method == "" {
		method = http.MethodGet
	}
	op := preparedOp{
		kind:   kind,
		method: method,
		path:   p.Path,
		query:  p.Query,
		header: cloneHeader(p.Header),
	}

	switch kind {
	case KindKey:
		// The public model catalog does not authenticate an OpenRouter key.
		op.parse = func(result *Result, data []byte) {
			if _, err := nativeusage.DecodeOpenRouter(data); err != nil {
				result.Message = "Inconclusive — upstream did not return a usable OpenRouter key summary"
				return
			}
			result.OK, result.Message = true, "Connected — OpenRouter accepted the key"
		}
		return op, ""
	case KindModels:
		op.parse = applyModelsResult
		return op, ""
	case KindSearch:
		return prepareSearchOp(op, p)
	case KindClassification:
		return prepareClassifyOp(op, p)
	case KindEmbeddings:
		return prepareEmbeddingsOp(op, p)
	case KindVoices:
		op.parse = applyVoicesResult
		return op, ""
	case KindChat:
		return prepareChatOp(op, p)
	default:
		return preparedOp{}, "Unsupported test operation"
	}
}

func prepareSearchOp(op preparedOp, p Probe) (preparedOp, string) {
	query, msg := validateProbeInput(p.Input, defaultSearchQuery, maxSearchInputRunes, false)
	if msg != "" {
		return preparedOp{}, msg
	}
	spec, err := search.BuildProbeRequest(p.profile, query, searchMaxResults)
	if err != nil {
		return preparedOp{}, "Could not build the test request"
	}
	op.method = spec.Method
	if op.path == "" {
		op.path = spec.Path
	}
	op.query = joinQuery(op.query, spec.Query)
	op.header = mergeHeaders(spec.Header, op.header)
	op.body = spec.Body
	profile := p.profile
	op.parse = func(res *Result, data []byte) {
		applySearchResult(res, profile, data)
	}
	return op, ""
}

func prepareClassifyOp(op preparedOp, p Probe) (preparedOp, string) {
	text, msg := validateProbeInput(p.Input, defaultClassifyInput, maxTextInputRunes, true)
	if msg != "" {
		return preparedOp{}, msg
	}
	req, err := buildClassifyRequest(p.profile, text)
	if err != nil {
		return preparedOp{}, "Could not build the test request"
	}
	body, decode, err := classifyCodec(p.profile, req)
	if err != nil {
		return preparedOp{}, "Could not build the test request"
	}
	op.body = body
	op.parse = func(res *Result, data []byte) {
		applyClassifyResult(res, data, decode)
	}
	return op, ""
}

func prepareEmbeddingsOp(op preparedOp, p Probe) (preparedOp, string) {
	text, msg := validateProbeInput(p.Input, defaultEmbedInput, maxTextInputRunes, true)
	if msg != "" {
		return preparedOp{}, msg
	}
	body, err := buildEmbeddingBody(p.profile, text)
	if err != nil {
		return preparedOp{}, "Could not build the test request"
	}
	op.body = body
	op.parse = applyEmbeddingsResult
	return op, ""
}

func validateProbeInput(raw, fallback string, maxRunes int, allowNewlines bool) (string, string) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return fallback, ""
	}
	if !utf8.ValidString(text) {
		return "", "Test input must be valid UTF-8"
	}
	if hasDisallowedControl(text, allowNewlines) {
		return "", "Test input contains unsupported control characters"
	}
	if len(text) > maxInputBytes || utf8.RuneCountInString(text) > maxRunes {
		return "", fmt.Sprintf("Test input is too long (maximum %d characters)", maxRunes)
	}
	return text, ""
}

func hasDisallowedControl(s string, allowNewlines bool) bool {
	for _, r := range s {
		if r == 0x7f || (r < 0x20 && !(allowNewlines && (r == '\n' || r == '\r' || r == '\t'))) {
			return true
		}
	}
	return false
}

func buildClassifyRequest(profile, text string) (classify.Request, error) {
	model, ok := classifyModelForProfile(profile)
	if !ok {
		return classify.Request{}, fmt.Errorf("unsupported classifier profile")
	}
	state, err := json.Marshal(text)
	if err != nil {
		return classify.Request{}, err
	}
	return classify.Request{
		Model: model,
		State: state,
		Questions: map[string]classify.Question{
			classifyQuestionID: {
				Type:         classify.TypeChoice,
				Instructions: json.RawMessage(`"Classify the support message into the best matching category."`),
				Criteria:     json.RawMessage(`{"Billing":"Invoices, payments, charges, refunds, or subscription billing issues","Technical":"Software bugs, errors, outages, configuration, or technical troubleshooting"}`),
			},
		},
	}, nil
}

func classifyModelForProfile(profile string) (string, bool) {
	switch profile {
	case "typesafe":
		return config.DefaultTypeSafeModel, true
	case "openai-decisions":
		return openai.DefaultModel, true
	case "cloudflare-clef":
		return cloudflare.DefaultModel, true
	default:
		return "", false
	}
}

func classifyCodec(profile string, req classify.Request) ([]byte, func([]byte) (*classify.Response, error), error) {
	switch profile {
	case "typesafe":
		body, err := typesafe.EncodeRequest(req)
		return body, func(data []byte) (*classify.Response, error) { return typesafe.DecodeResponse(data, req) }, err
	case "openai-decisions":
		body, err := openai.EncodeRequest(req)
		return body, func(data []byte) (*classify.Response, error) { return openai.DecodeResponse(data, req) }, err
	case "cloudflare-clef":
		body, err := cloudflare.EncodeRequest(req)
		return body, func(data []byte) (*classify.Response, error) { return cloudflare.DecodeResponse(data, req) }, err
	default:
		return nil, nil, fmt.Errorf("unsupported classifier profile")
	}
}

func buildEmbeddingBody(profile, text string) ([]byte, error) {
	switch profile {
	case "voyage":
		return json.Marshal(struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}{
			Model: config.DefaultEmbedVoyageModel,
			Input: []string{text},
		})
	case "jina":
		return json.Marshal(struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Normalized bool     `json:"normalized"`
		}{
			Model:      config.DefaultEmbedJinaModel,
			Input:      []string{text},
			Normalized: true,
		})
	default:
		return nil, fmt.Errorf("unsupported embeddings profile")
	}
}

func applyModelsResult(res *Result, data []byte) {
	count, sample, ok := parseModelsCatalog(data)
	if !ok {
		res.Message = "Inconclusive — upstream did not return a recognized model catalog"
		return
	}
	res.OK = true
	res.Models = count
	res.Sample = sample
	switch count {
	case 1:
		res.Message = "Connected — 1 model available"
	default:
		res.Message = fmt.Sprintf("Connected — %d models available", count)
	}
}

func parseModelsCatalog(data []byte) (int, []string, bool) {
	obj, ok := decodeJSONObject(data)
	if !ok {
		return 0, nil, false
	}
	var entries []map[string]any
	recognized := false
	for _, field := range []string{"data", "models"} {
		raw, exists := obj[field]
		if !exists {
			continue
		}
		items, valid := decodeMapArray(raw)
		if !valid {
			return 0, nil, false
		}
		recognized = true
		entries = append(entries, items...)
	}
	if !recognized {
		return 0, nil, false
	}
	var sample []string
	for _, entry := range entries {
		if len(sample) == sampled {
			break
		}
		if id, found := extractModelID(entry); found {
			sample = append(sample, id)
		}
	}
	if len(entries) > 0 && len(sample) == 0 {
		return 0, nil, false
	}
	return len(entries), sample, true
}

func extractModelID(entry map[string]any) (string, bool) {
	for _, key := range []string{"id", "slug", "name"} {
		id, ok := entry[key].(string)
		if !ok || id == "" || len(id) > 128 || hasDisallowedControl(id, false) {
			continue
		}
		return strings.TrimPrefix(id, "models/"), true
	}
	return "", false
}

func applySearchResult(res *Result, profile string, data []byte) {
	count, err := search.ParseProbeResponse(profile, data)
	if err != nil {
		res.Message = "Inconclusive — upstream did not return a recognized search response"
		return
	}
	res.OK = true
	if count == 1 {
		res.Message = "Connected — search returned 1 result"
		return
	}
	res.Message = fmt.Sprintf("Connected — search returned %d results", count)
}

func applyClassifyResult(res *Result, data []byte, decode func([]byte) (*classify.Response, error)) {
	if _, ok := decodeJSONObject(data); !ok {
		res.Message = "Inconclusive — upstream did not return a recognized classification response"
		return
	}
	resp, err := decode(data)
	if err != nil {
		res.Message = "Inconclusive — upstream did not return a recognized classification response"
		return
	}
	ans, ok := resp.Answers[classifyQuestionID]
	if !ok || ans.Choice == nil {
		res.Message = "Inconclusive — upstream did not return a recognized classification choice"
		return
	}
	choice := *ans.Choice
	if choice != choiceBilling && choice != choiceTechnical {
		res.Message = "Inconclusive — upstream returned an unexpected classification choice"
		return
	}
	res.OK = true
	if prob, hasProb := ans.Probabilities[choice]; hasProb && !math.IsNaN(prob) && prob >= 0 && prob <= 1 {
		res.Message = fmt.Sprintf("Connected — classified as %s (%.0f%%)", choice, prob*100)
		return
	}
	res.Message = fmt.Sprintf("Connected — classified as %s", choice)
}

func applyEmbeddingsResult(res *Result, data []byte) {
	count, dims, ok := parseEmbeddingsResponse(data)
	if !ok {
		res.Message = "Inconclusive — upstream did not return a recognized embeddings response"
		return
	}
	res.OK = true
	if count == 1 {
		res.Message = fmt.Sprintf("Connected — returned %d-dimensional embedding", dims)
		return
	}
	res.Message = fmt.Sprintf("Connected — returned %d embeddings (%d dimensions)", count, dims)
}

func parseEmbeddingsResponse(data []byte) (int, int, bool) {
	obj, ok := decodeJSONObject(data)
	if !ok {
		return 0, 0, false
	}
	raw, exists := obj["data"]
	if !exists {
		return 0, 0, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return 0, 0, false
	}
	var items []struct {
		Embedding []float64 `json:"embedding"`
	}
	if json.Unmarshal(trimmed, &items) != nil || len(items) == 0 {
		return 0, 0, false
	}
	dims := len(items[0].Embedding)
	if dims == 0 {
		return 0, 0, false
	}
	for _, item := range items {
		if len(item.Embedding) == 0 {
			return 0, 0, false
		}
	}
	return len(items), dims, true
}

func applyVoicesResult(res *Result, data []byte) {
	count, ok := parseVoicesResponse(data)
	if !ok {
		res.Message = "Inconclusive — upstream did not return a recognized voices response"
		return
	}
	res.OK = true
	if count == 1 {
		res.Message = "Connected — 1 voice available"
		return
	}
	res.Message = fmt.Sprintf("Connected — %d voices available", count)
}

func parseVoicesResponse(data []byte) (int, bool) {
	obj, ok := decodeJSONObject(data)
	if !ok {
		return 0, false
	}
	raw, exists := obj["voices"]
	if !exists {
		return 0, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return 0, false
	}
	var voices []struct {
		VoiceID string `json:"voice_id"`
		Name    string `json:"name"`
	}
	if json.Unmarshal(trimmed, &voices) != nil {
		return 0, false
	}
	if len(voices) > 0 && !hasRecognizedVoice(voices) {
		return 0, false
	}
	return len(voices), true
}

func hasRecognizedVoice(voices []struct {
	VoiceID string `json:"voice_id"`
	Name    string `json:"name"`
}) bool {
	for _, v := range voices {
		if strings.TrimSpace(v.VoiceID) != "" || strings.TrimSpace(v.Name) != "" {
			return true
		}
	}
	return false
}

func decodeJSONObject(data []byte) (map[string]json.RawMessage, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	return obj, true
}

func decodeMapArray(raw json.RawMessage) ([]map[string]any, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, false
	}
	var items []map[string]any
	if json.Unmarshal(trimmed, &items) != nil {
		return nil, false
	}
	return items, true
}

func joinQuery(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "&" + b
	}
}

func cloneHeader(h http.Header) http.Header {
	if len(h) == 0 {
		return nil
	}
	out := make(http.Header, len(h))
	applyHeaders(out, h)
	return out
}

func mergeHeaders(base, override http.Header) http.Header {
	if len(base) == 0 {
		return cloneHeader(override)
	}
	out := cloneHeader(base)
	applyHeaders(out, override)
	return out
}
