package proxy

import (
	"net/url"

	"github.com/term-llm/term-llm/internal/app/proxy/forwardhttp"
	"github.com/term-llm/term-llm/internal/app/proxy/providerplan"
)

const relayFamily = providerplan.RelayFamily

func (r activeRoute) relayHeaders() forwardhttp.RelayHeaders {
	return forwardhttp.RelayHeaders{Auth: r.CallerAuth.Header, Fixed: r.headers, Slots: r.ClientValues}
}

// Use the same redaction as paths without interpreting literal percent escapes.
func (s *Service) relayHistoryRedactor(token string, snap *snapshot) func(string) string {
	return func(value string) string { return s.redactPath(url.PathEscape(value), token, snap) }
}
