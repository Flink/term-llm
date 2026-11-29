package mentionsearch

import (
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/mentions"
)

func (s *Search) populateModelMentions(host Host, response *Response, text string, cursor int, active mentions.ActiveToken) {
	if active.Quoted || active.Agent || len(active.Query) < 2 {
		return
	}
	var providers []mentions.ModelProvider
	var live []bool
	if host.MentionConfig() != nil {
		for _, provider := range host.MentionProviders() {
			providers = append(providers, mentions.ModelProvider{ID: provider.Name})
			live = append(live, provider.SupportsListModels)
		}
	}
	token, ok := mentions.ActiveModelToken(text, cursor, providers)
	if !ok {
		return
	}
	for i := range providers {
		provider := &providers[i]
		if token.EffortStep && !mentionEffortProvider(token.Reference, provider.ID) {
			continue
		}
		var pending bool
		provider.Models, pending = s.ModelOptions(host, provider.ID, live[i], time.Now())
		response.ModelsPending = response.ModelsPending || pending
	}
	response.Active = true
	response.ModelOnly = token.Owns()
	response.ModelToken = mentionWireToken(text, token.ActiveToken)
	for _, row := range mentions.CompleteModels(token, providers) {
		response.ModelItems = append(response.ModelItems, ModelItem(row))
	}
}

func mentionEffortProvider(reference, provider string) bool {
	id, _, ok := strings.Cut(reference, ":")
	return ok && strings.EqualFold(id, provider)
}

func (s *Search) ModelOptions(host Host, provider string, live bool, now time.Time) ([]mentions.ModelOption, bool) {
	// The picker endpoint's fresh upstream cache can answer without scheduling
	// another refresh. Never wait for a constructor holding modelsMu.
	if models := host.CachedMentionModels(provider, now); len(models) != 0 {
		return llm.MentionModelOptions(host.MentionConfig(), provider, models), false
	}
	if live {
		options, pending := s.mentionModels.Snapshot(provider, now, host.RefreshMentionModels)
		if options != nil {
			return options, pending
		}
		return llm.LocalMentionModelOptions(host.MentionConfig(), provider), pending
	}
	return llm.LocalMentionModelOptions(host.MentionConfig(), provider), false
}
