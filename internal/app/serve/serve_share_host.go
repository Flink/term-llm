package serve

import (
	"github.com/term-llm/term-llm/internal/app/serve/sharing"
	"github.com/term-llm/term-llm/internal/config"
	"github.com/term-llm/term-llm/internal/session"
)

func (s *serveServer) SharingConfig() *config.Config { return s.cfgRef }
func (s *serveServer) SharingStore() session.Store   { return s.store }

var _ sharing.Host = (*serveServer)(nil)
