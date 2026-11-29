package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/hub"
)

func openProjection(t *testing.T) *hub.AttentionProjectionStore {
	t.Helper()
	p, err := hub.OpenAttentionProjectionStore(filepath.Join(t.TempDir(), "attention.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func seedRows(t *testing.T, s *hub.AttentionProjectionStore, node, store string, a ...hub.SessionActivity) {
	t.Helper()
	if err := s.ReplaceNode(context.Background(), node, store, "", a); err != nil {
		t.Fatal(err)
	}
}

func requireKeys(t *testing.T, s *hub.AttentionProjectionStore, want ...string) {
	t.Helper()
	a, _, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(a))
	for _, v := range a {
		got = append(got, v.NodeID+"/"+v.SessionID+"/"+v.Kind+fmt.Sprintf("@%d", v.AttentionSeq))
	}
	sort.Strings(got)
	sort.Strings(want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func doClear(h http.Handler, target string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, target, strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func requireClear(t *testing.T, r *httptest.ResponseRecorder, cleared, failed int64) {
	t.Helper()
	if r.Code != http.StatusOK {
		t.Fatalf("clear status = %d, body=%s", r.Code, r.Body.String())
	}
	var v struct {
		Cleared int64 `json:"cleared"`
		Failed  int64 `json:"failed"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", r.Body.String(), err)
	}
	if v.Cleared != cleared || v.Failed != failed {
		t.Fatalf("clear = %d/%d, want %d/%d", v.Cleared, v.Failed, cleared, failed)
	}
}

func seenSession(path string) string {
	p := strings.TrimSuffix(path, "/attention/seen")
	return p[strings.LastIndex(p, "/")+1:]
}
