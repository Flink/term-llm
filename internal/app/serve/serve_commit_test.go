package serve

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func decodeBody[T any](t *testing.T, rr *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(rr.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode %d %s: %v", rr.Code, rr.Body.String(), err)
	}
	return value
}
