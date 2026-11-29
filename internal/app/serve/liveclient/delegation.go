package liveclient

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/live"
)

// Host supplies one call's delegation mailbox and a host-side busy check. The
// mailbox retains ownership of locking and result-channel closure.
type Host interface {
	Available() bool
	ResultID(string) string
	BoundSession() string
	Busy(string) bool
	BeginDelegation(string, string, string) (<-chan struct{}, error)
	FinishDelegation(string) (*DelegationResult, bool)
	ResendDelegation(string)
}

// Delegator sends voice work to the authenticated device. It deliberately does
// not implement live.SteeringDelegator: the controller owns its serial lane.
type Delegator struct {
	host           Host
	resendInterval time.Duration
	timeout        time.Duration
}

// NewDelegator binds the serial device lane to one live call's mailbox.
func NewDelegator(host Host, resendInterval, timeout time.Duration) *Delegator {
	return &Delegator{host: host, resendInterval: resendInterval, timeout: timeout}
}

// DelegationResult is one terminal answer for a client-owned
// delegation. Exactly one of Output and Error is set; both are already trimmed,
// so a replay can be compared byte for byte against what was accepted.
type DelegationResult struct {
	Output string
	Error  string
}

// Run publishes one delegation to the client and waits for its result.
func (d *Delegator) Run(ctx context.Context, request live.DelegationRequest, emit func(live.DelegationChunk)) error {
	input := strings.TrimSpace(request.Input)
	if input == "" {
		return errors.New("the voice delegation contained no request")
	}
	if !d.host.Available() {
		return errors.New("the session runtime is unavailable")
	}
	delegationID := strings.TrimSpace(request.ID)
	if delegationID == "" {
		// Without an id the client cannot address a result back, and the host cannot
		// match one. Fail loudly rather than publish a request nobody can answer.
		return errors.New("the voice delegation has no identifier the device can answer")
	}
	delegationID = d.host.ResultID(delegationID)
	sessionID := d.host.BoundSession()
	if sessionID == "" {
		return errors.New("the live call is not bound to a chat session")
	}
	// Ask the host, not the device, whether the session is busy. The controller
	// already knows how to wait out a busy session — it speaks one notice and
	// retries — and letting the client discover a 409 from /v1/responses instead
	// would make client mode behave differently from server mode.
	if d.host.Busy(sessionID) {
		return live.ErrDelegationBusy
	}
	done, err := d.host.BeginDelegation(delegationID, sessionID, input)
	if err != nil {
		return err
	}
	reason := d.wait(ctx, done, delegationID)
	accepted, abandoned := d.host.FinishDelegation(delegationID)
	switch {
	case accepted != nil && accepted.Error != "":
		return errors.New(accepted.Error)
	case accepted != nil:
		emit(live.DelegationChunk{Channel: live.ChannelSpeakable, Text: accepted.Output})
		return nil
	case abandoned:
		return errors.New("the live call ended before the device answered")
	case reason != nil:
		return reason
	}
	// done only closes with a result or an abandonment recorded, so this is
	// unreachable — but reporting nil here would speak a silent success.
	return errors.New("the delegation ended without an answer")
}

// wait blocks until the delegation resolves, republishing the request meanwhile,
// and reports why the wait ended when it was not the device answering.
func (d *Delegator) wait(ctx context.Context, done <-chan struct{}, delegationID string) error {
	resend := time.NewTicker(d.resendInterval)
	defer resend.Stop()
	timeout := time.NewTimer(d.timeout)
	defer timeout.Stop()
	for {
		select {
		case <-done:
			return nil
		case <-resend.C:
			d.host.ResendDelegation(delegationID)
		case <-timeout.C:
			return errors.New("the device did not answer this request in time")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// DelegationResultRequest is one terminal answer from the client.
type DelegationResultRequest struct {
	Output string `json:"output"`
	Error  string `json:"error"`
	// ResponseID is logged for correlation, never trusted, and ignored when a
	// replay is compared. SessionID is an optional consistency check against the
	// binding the server captured when it published the request.
	ResponseID string `json:"response_id"`
	SessionID  string `json:"session_id"`
}

// ValidateDelegationResult validates one result body. An empty output is a failure,
// not a success with nothing to say, which matches how a delegated turn that
// produces no text is already treated.
//
// Trimming and capping happen here rather than at the comparison, so the accepted
// value and every later replay are normalised the same way: a retry that differs
// only in whitespace is the same answer, not a contradiction.
func ValidateDelegationResult(request DelegationResultRequest) (DelegationResult, error) {
	output, failure := strings.TrimSpace(request.Output), strings.TrimSpace(request.Error)
	switch {
	case output != "" && failure != "":
		return DelegationResult{}, errors.New("provide exactly one of output or error")
	case failure != "":
		// Unlike output, which the controller truncates before speaking, this text is
		// also published verbatim as the delegation's failure text, so it is capped
		// here rather than trusted at the 64 KiB body limit.
		if len(failure) > DelegationFailureLimitBytes {
			failure = strings.ToValidUTF8(failure[:DelegationFailureLimitBytes], "") + "…"
		}
		return DelegationResult{Error: failure}, nil
	case output != "":
		return DelegationResult{Output: output}, nil
	default:
		return DelegationResult{}, errors.New("provide exactly one of output or error, neither of them blank")
	}
}
