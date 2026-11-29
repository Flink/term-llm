package serve

import (
	"context"
	"time"

	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/mentions"
)

func (s *serveServer) CachedMentionModels(provider string, now time.Time) []core.ModelInfo {
	if !s.modelsMu.TryLock() {
		return nil
	}
	defer s.modelsMu.Unlock()
	if entry := s.modelsCache[provider]; now.Before(entry.expiresAt) {
		// The cache replaces whole entries and never mutates their rows.
		return entry.models
	}
	return nil
}

func (s *serveServer) RefreshMentionModels(ctx context.Context, provider string) []mentions.ModelOption {
	ctx, cancel := s.contextWithShutdown(ctx)
	defer cancel()
	models, effective, err := s.listModels(ctx, provider, false)
	if err != nil || ctx.Err() != nil || len(models) == 0 {
		return nil
	}
	return llm.MentionModelOptions(s.cfgRef, effective, models)
}
