package branchnotes

import (
	"context"

	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/llm/engine"
	"github.com/term-llm/term-llm/internal/session"
)

// Host supplies consistent run snapshots, lock guards and root-owned projections.
type Host interface {
	Store() session.Store
	SampleActiveRun(sessionID string) ActiveRun
	LockSourceRuntime(sessionID string) (func(), bool)
	GeneratePathNote(context.Context, string, []core.Message, string, engine.PathNotesConfig) (*session.BranchPathNote, int, string)
	SessionEntry(child, source *session.Session) any
	PublishBranchEvent(kind, sessionID, parentID string, revision int64, reason string)
	ValidateContext(mode, focus string) (string, string, int, string)
	WorkContext(context.Context) (context.Context, context.CancelFunc)
}

// Component serves conversation branching and web path-note generation.
type Component struct {
	host     Host
	registry *Registry
}

// New constructs the web component with the registry shared by branch consumers.
func New(host Host, registry *Registry) *Component { return &Component{host: host, registry: registry} }
