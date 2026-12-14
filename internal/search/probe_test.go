package search

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

func TestBuildProbeRequestAllProfiles(t *testing.T) {
	profiles := []string{"brave", "exa", "tavily", "perplexity", "parallel", "youcom", "keenable", "sofya"}
	for _, provider := range profiles {
		t.Run(provider, func(t *testing.T) {
			spec, err := BuildProbeRequest(provider, "  Go & HTTP  ", 1)
			if err != nil {
				t.Fatalf("BuildProbeRequest(%q): %v", provider, err)
			}
			if spec.Path == "" || spec.Path[0] == '/' {
				t.Fatalf("path = %q, want relative non-empty", spec.Path)
			}
			if provider == "brave" {
				if spec.Method != http.MethodGet || spec.Path != "web/search" || len(spec.Body) != 0 {
					t.Fatalf("unexpected brave spec: %+v", spec)
				}
				q, err := url.ParseQuery(spec.Query)
				if err != nil || q.Get("q") != "Go & HTTP" || q.Get("count") != "1" {
					t.Fatalf("unexpected brave query: %q", spec.Query)
				}
				return
			}
			if spec.Method != http.MethodPost || spec.Path != "search" {
				t.Fatalf("unexpected spec: %s %s", spec.Method, spec.Path)
			}
			var payload map[string]any
			if err := json.Unmarshal(spec.Body, &payload); err != nil {
				t.Fatalf("invalid json body %s: %v", spec.Body, err)
			}
			if provider == "youcom" && spec.Header.Get("User-Agent") != youcomUserAgent {
				t.Fatalf("youcom User-Agent = %q, want %q", spec.Header.Get("User-Agent"), youcomUserAgent)
			}
		})
	}
	if _, err := BuildProbeRequest("exa", "   ", 1); err == nil {
		t.Fatal("expected error for blank query")
	}
	if _, err := BuildProbeRequest("unknown", "hello", 1); err == nil {
		t.Fatal("expected error for unknown provider")
	}
}

func TestParseProbeResponseValidation(t *testing.T) {
	validCases := []struct {
		provider string
		body     string
		want     int
	}{
		{"brave", `{"web":{"results":[{"title":"Go","url":"https://go.dev","description":"Go lang"}]}}`, 1},
		{"brave", `{"web":{"results":[]}}`, 0},
		{"brave", `{"type":"search","query":{"original":"zz"}}`, 0},
		{"exa", `{"results":[{"title":"Go","url":"https://go.dev"}]}`, 1},
		{"tavily", `{"results":[{"title":"A","url":"https://a.test"},{"title":"B","url":"https://b.test"}]}`, 2},
		{"perplexity", `{"results":[{"title":"A","url":"https://a.test","snippet":"s"}]}`, 1},
		{"parallel", `{"results":[{"title":"A","url":"https://a.test","excerpts":["e"]}]}`, 1},
		{"keenable", `{"results":[{"title":"A","url":"https://a.test","snippet":"s"}]}`, 1},
		{"sofya", `{"results":[{"title":"A","url":"https://a.test","description":"d"}]}`, 1},
		{"youcom", `{"results":{"web":[{"title":"W","url":"https://w.test"}],"news":[{"title":"N","url":"https://n.test"}]}}`, 2},
		{"youcom", `{"results":{"web":[]}}`, 0},
	}
	for _, tc := range validCases {
		got, err := ParseProbeResponse(tc.provider, []byte(tc.body))
		if err != nil || got != tc.want {
			t.Errorf("ParseProbeResponse(%s, %s) = (%d, %v), want (%d, nil)", tc.provider, tc.body, got, err, tc.want)
		}
	}

	invalidBodies := []string{
		``,
		`<html><body>login</body></html>`,
		`not json`,
		`{}`,
		`{"status":"ok"}`,
		`{"results":null}`,
		`{"results":"not-array"}`,
		`{"results":[{}]}`,
		`{"results":[null]}`,
		`{"web":null}`,
		`{"web":{}}`,
		`{"results":{}}`,
		`{"results":[{"title":"A","url":"https://a.test"}]}<html>`,
	}
	for _, provider := range []string{"brave", "exa", "tavily", "perplexity", "parallel", "youcom", "keenable", "sofya"} {
		for _, body := range invalidBodies {
			if _, err := ParseProbeResponse(provider, []byte(body)); err == nil {
				t.Errorf("ParseProbeResponse(%s, %q) succeeded, want error", provider, body)
			}
		}
	}
}
