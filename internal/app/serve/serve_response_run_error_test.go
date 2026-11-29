package serve

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// Every response-run surface, including a failed model swap, reports a storage
// failure as the server's fault rather than the client's.
func TestResponseRunErrorType(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("run: %w", context.DeadlineExceeded), "timeout_error"},
		{errServeSessionBusy, "conflict_error"},
		{fmt.Errorf("%w: disk full", errServeSessionPersistence), "server_error"},
		{errors.New("bad input"), "invalid_request_error"},
	} {
		if got := responseRunErrorType(tc.err); got != tc.want {
			t.Errorf("responseRunErrorType(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
