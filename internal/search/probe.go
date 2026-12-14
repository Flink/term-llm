package search

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ProbeRequestSpec is a provider-native search request shape without
// credentials. Path is relative to the route upstream root (no leading slash).
type ProbeRequestSpec struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   []byte
}

// BuildProbeRequest constructs the provider-native search request for a proxy
// search profile using the same wire types as the real search client.
func BuildProbeRequest(provider, query string, maxResults int) (ProbeRequestSpec, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return ProbeRequestSpec{}, fmt.Errorf("empty query")
	}
	if maxResults <= 0 {
		maxResults = 1
	}
	if maxResults > 20 {
		maxResults = 20
	}

	switch provider {
	case "brave":
		params := url.Values{}
		params.Set("q", query)
		params.Set("count", strconv.Itoa(maxResults))
		return ProbeRequestSpec{Method: http.MethodGet, Path: "web/search", Query: params.Encode()}, nil
	case "exa":
		return marshalProbePOST("search", nil, exaRequest{Query: query, NumResults: maxResults, Type: "auto"})
	case "tavily":
		return marshalProbePOST("search", nil, tavilyRequest{
			Query:         query,
			SearchDepth:   "basic",
			MaxResults:    maxResults,
			Topic:         "general",
			IncludeAnswer: false,
		})
	case "perplexity":
		return marshalProbePOST("search", nil, perplexityRequest{Query: query, MaxResults: maxResults})
	case "parallel":
		return marshalProbePOST("search", nil, parallelRequest{
			SearchQueries:    []string{query},
			Mode:             "basic",
			AdvancedSettings: parallelAdvancedSettings{MaxResults: maxResults},
		})
	case "youcom":
		hdr := http.Header{"User-Agent": {youcomUserAgent}}
		return marshalProbePOST("search", hdr, youcomKeyedRequest{Query: query, Count: maxResults})
	case "keenable":
		return marshalProbePOST("search", nil, keenableRequest{Query: query, MaxResults: maxResults})
	case "sofya":
		return marshalProbePOST("search", nil, sofyaRequest{Query: query, SearchDepth: "snippets", MaxResults: maxResults})
	default:
		return ProbeRequestSpec{}, fmt.Errorf("unsupported search probe provider %q", provider)
	}
}

func marshalProbePOST(path string, header http.Header, payload any) (ProbeRequestSpec, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return ProbeRequestSpec{}, fmt.Errorf("marshal probe request: %w", err)
	}
	return ProbeRequestSpec{
		Method: http.MethodPost,
		Path:   path,
		Header: header,
		Body:   body,
	}, nil
}

// ParseProbeResponse validates a 200 OK search response body against the
// provider's wire schema and returns the number of parsed results. It rejects
// malformed JSON, HTML, trailing data, and objects lacking the expected results
// container.
func ParseProbeResponse(provider string, body []byte) (int, error) {
	obj, ok := decodeSingleJSONObject(body)
	if !ok {
		return 0, fmt.Errorf("invalid %s response JSON", provider)
	}
	switch provider {
	case "brave":
		return parseBraveProbeResponse(obj)
	case "exa":
		return parseResultsArray(obj, "exa", func(r exaResult) bool { return nonEmpty(r.URL, r.Title) })
	case "tavily":
		return parseResultsArray(obj, "tavily", func(r tavilyResult) bool { return nonEmpty(r.URL, r.Title) })
	case "perplexity":
		return parseResultsArray(obj, "perplexity", func(r perplexityResult) bool { return nonEmpty(r.URL, r.Title) })
	case "parallel":
		return parseResultsArray(obj, "parallel", func(r parallelResult) bool {
			return nonEmpty(r.URL) || (r.Title != nil && nonEmpty(*r.Title))
		})
	case "keenable":
		return parseResultsArray(obj, "keenable", func(r keenableResult) bool { return nonEmpty(r.URL, r.Title) })
	case "sofya":
		return parseResultsArray(obj, "sofya", func(r sofyaResult) bool { return nonEmpty(r.URL, r.Title) })
	case "youcom":
		return parseYouComProbeResponse(obj)
	default:
		return 0, fmt.Errorf("unsupported search probe provider %q", provider)
	}
}

func parseBraveProbeResponse(obj map[string]json.RawMessage) (int, error) {
	if rawWeb, ok := obj["web"]; ok {
		webObj, valid := decodeSingleJSONObject(rawWeb)
		if !valid {
			return 0, fmt.Errorf("brave response web field is not an object")
		}
		return parseResultsArray(webObj, "brave", func(r braveResult) bool { return nonEmpty(r.URL, r.Title) })
	}
	// Brave omits "web" on valid zero-result responses that still carry
	// {"type":"search","query":{...}}.
	var respType string
	if rawType, ok := obj["type"]; ok && json.Unmarshal(rawType, &respType) == nil && respType == "search" {
		if rawQuery, hasQuery := obj["query"]; hasQuery {
			if _, valid := decodeSingleJSONObject(rawQuery); valid {
				return 0, nil
			}
		}
	}
	return 0, fmt.Errorf("brave response missing web results")
}

func parseYouComProbeResponse(obj map[string]json.RawMessage) (int, error) {
	rawResults, ok := obj["results"]
	if !ok {
		return 0, fmt.Errorf("youcom response missing results")
	}
	resObj, valid := decodeSingleJSONObject(rawResults)
	if !valid {
		return 0, fmt.Errorf("youcom results field is not an object")
	}
	recognized := false
	total := 0
	for _, key := range []string{"web", "news"} {
		raw, exists := resObj[key]
		if !exists {
			continue
		}
		items, err := decodeStrictArray[youcomResult](raw)
		if err != nil {
			return 0, fmt.Errorf("youcom results.%s: %w", key, err)
		}
		if err := validateResultItems(items, func(r youcomResult) bool { return nonEmpty(r.URL, r.Title) }); err != nil {
			return 0, fmt.Errorf("youcom results.%s: %w", key, err)
		}
		recognized = true
		total += len(items)
	}
	if !recognized {
		return 0, fmt.Errorf("youcom results missing web and news arrays")
	}
	return total, nil
}

func parseResultsArray[T any](obj map[string]json.RawMessage, provider string, validItem func(T) bool) (int, error) {
	raw, ok := obj["results"]
	if !ok {
		return 0, fmt.Errorf("%s response missing results", provider)
	}
	items, err := decodeStrictArray[T](raw)
	if err != nil {
		return 0, fmt.Errorf("%s results: %w", provider, err)
	}
	if err := validateResultItems(items, validItem); err != nil {
		return 0, fmt.Errorf("%s results: %w", provider, err)
	}
	return len(items), nil
}

func validateResultItems[T any](items []T, valid func(T) bool) error {
	if len(items) == 0 {
		return nil
	}
	for _, item := range items {
		if valid(item) {
			return nil
		}
	}
	return fmt.Errorf("entries missing recognizable result fields")
}

func nonEmpty(values ...string) bool {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func decodeStrictArray[T any](raw json.RawMessage) ([]T, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("expected JSON array")
	}
	var items []T
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func decodeSingleJSONObject(data []byte) (map[string]json.RawMessage, bool) {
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
