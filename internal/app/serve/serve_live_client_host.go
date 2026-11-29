package serve

import (
	"github.com/term-llm/term-llm/internal/app/serve/liveclient"
	"github.com/term-llm/term-llm/internal/linkeddevices"
)

// liveClientHost keeps the call mailbox and kernel's active-run lookup in root.
// Begin/finish/resend use exactly the existing liveSession critical sections.
type liveClientHost struct {
	server *serveServer
	record *liveSession
}

var _ liveclient.Host = liveClientHost{}

func (h liveClientHost) Available() bool { return h.server != nil && h.record != nil }
func (h liveClientHost) ResultID(id string) string {
	if h.record.linkedOwner != nil {
		return linkeddevices.ToolResultID(id)
	}
	return id
}
func (h liveClientHost) BoundSession() string { return h.record.boundSession() }
func (h liveClientHost) Busy(id string) bool {
	return h.server.ensureResponseRuns().activeRunID(id) != ""
}
func (h liveClientHost) BeginDelegation(id, sessionID, input string) (<-chan struct{}, error) {
	return h.record.beginClientDelegation(id, sessionID, input)
}
func (h liveClientHost) FinishDelegation(id string) (*liveclient.DelegationResult, bool) {
	return h.record.finishClientDelegation(id)
}
func (h liveClientHost) ResendDelegation(id string) { h.record.resendClientDelegation(id) }
