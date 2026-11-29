package serve

import (
	"context"
	"sync"

	"github.com/term-llm/term-llm/internal/app/serve/branchnotes"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/llm/engine"
	"github.com/term-llm/term-llm/internal/session"
)

type branchComponent struct {
	once                  sync.Once
	component             *branchnotes.Component
	branchNotes           branchnotes.Registry
	branchPathNoteFlights sync.Map // shared durable-response path-note flights
}

type branchHostAdapter struct{ server *serveServer }

func (h branchHostAdapter) Store() session.Store { return h.server.store }
func (h branchHostAdapter) SampleActiveRun(sessionID string) branchnotes.ActiveRun {
	if h.server.responseRuns == nil {
		return branchnotes.ActiveRun{}
	}
	id := h.server.responseRuns.activeRunID(sessionID)
	if id == "" {
		return branchnotes.ActiveRun{}
	}
	run, ok := h.server.responseRuns.get(id)
	if !ok || run == nil {
		return branchnotes.ActiveRun{ResponseID: id}
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	sample := branchnotes.ActiveRun{ResponseID: id, Epoch: run.runEpoch, StartAnchorRowID: run.startAnchorRowID}
	if run.anchorAvailable {
		sample.AnchorRowID = run.anchorRowID
	}
	return sample
}

func (h branchHostAdapter) SessionEntry(child, source *session.Session) any {
	entry := h.server.webSessionEntryFromSession(child)
	entry.BranchParentSessionID, entry.BranchParentNumber = source.ID, source.Number
	return entry
}

func (h branchHostAdapter) LockSourceRuntime(sessionID string) (func(), bool) {
	return h.server.lockBranchSourceRuntime(sessionID)
}
func (h branchHostAdapter) GeneratePathNote(ctx context.Context, sourceID string, source []core.Message, mode string, cfg engine.PathNotesConfig) (*session.BranchPathNote, int, string) {
	return h.server.generateBranchPathNote(ctx, sourceID, source, mode, cfg)
}
func (h branchHostAdapter) PublishBranchEvent(kind, sessionID, parentID string, revision int64, reason string) {
	h.server.publishEvent(serveEventInput{Type: kind, SessionID: sessionID, ParentSessionID: parentID, TranscriptRev: revision, Reason: reason})
}
func (h branchHostAdapter) ValidateContext(mode, focus string) (string, string, int, string) {
	return branchContextRequestValues(&responsesBranchContextRequest{Mode: mode, Focus: focus})
}
func (h branchHostAdapter) WorkContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return detachedBranchWorkContext(ctx)
}

func (s *serveServer) branchFeature() *branchnotes.Component {
	if s == nil {
		return nil
	}
	c := &s.branchComponent
	c.once.Do(func() { c.component = branchnotes.New(branchHostAdapter{s}, &c.branchNotes) })
	return c.component
}
