package browserauth

import (
	"net/http"
	"time"

	"github.com/term-llm/term-llm/internal/app/serve/hub"
	"github.com/term-llm/term-llm/internal/app/serve/wire"
)

// Thin adapters keep the existing cmd call sites on the extracted hub limiter.
type ClientPeerResolver struct{ r *hub.ClientPeerResolver }

func NewClientPeerResolver(values []string) (*ClientPeerResolver, error) {
	r, err := hub.NewClientPeerResolver(values)
	if err != nil {
		return nil, err
	}
	return &ClientPeerResolver{r: r}, nil
}

func (r *ClientPeerResolver) peer(request *http.Request) string {
	if r == nil {
		return (*hub.ClientPeerResolver)(nil).Peer(request)
	}
	return r.r.Peer(request)
}

type AuthLimiter struct{ l *hub.AuthLimiter }

func NewAuthLimiter(now func() time.Time) *AuthLimiter {
	return &AuthLimiter{l: hub.NewAuthLimiter(now)}
}

func (l *AuthLimiter) allow(remote string) bool { return l.l.Allow(remote) }

func writeHubRateLimited(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "6")
	w.Header().Set("Cache-Control", "no-store")
	wire.WriteOpenAIError(w, http.StatusTooManyRequests, "rate_limited", "too many authentication requests")
}
