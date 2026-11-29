package serve

import (
	"context"
	"sync"

	"github.com/term-llm/term-llm/internal/app/serve/filechanges"
	"github.com/term-llm/term-llm/internal/filetrack"
	"github.com/term-llm/term-llm/internal/session"
)

type fileChangesComponent struct {
	once      sync.Once
	component *filechanges.Component
}

type fileChangesHostAdapter struct{ server *serveServer }

func (h fileChangesHostAdapter) Store() session.Store             { return h.server.store }
func (h fileChangesHostAdapter) StartupDir() string               { return h.server.startupDir }
func (h fileChangesHostAdapter) FileTrackStore() *filetrack.Store { return h.server.fileTrackStore() }
func (h fileChangesHostAdapter) ResolveCheckout(ctx context.Context, sess session.Session) (string, string, error) {
	binding, err := h.server.resolvePersistedProjectWorkspace(ctx, sess)
	return binding.RuntimeDir, binding.RepoRoot, err
}

func (s *serveServer) fileChangesFeature() *filechanges.Component {
	c := &s.fileChangesComponent
	c.once.Do(func() { c.component = filechanges.New(fileChangesHostAdapter{s}) })
	return c.component
}
