package hubhost

import (
	"net/http"

	"github.com/term-llm/term-llm/internal/app/serve/browserauth"
)

func (s *hubServer) browserAuth() *browserauth.Handler {
	return browserauth.NewHandler(s.passkey, browserauth.HandlerOptions{BasePath: s.basePath, Token: func() string { return s.token },
		PublicPath: s.publicPath, WriteShell: s.writeHubShell,
		Bypass: func(r *http.Request) bool { return hubNodeAuthRoute(r) || hubRegistrationRoute(r) },
		Prepare: func(r *http.Request) *http.Request {
			if hubDelegationOperatorRoute(r) {
				r = r.Clone(r.Context())
				r.Header = r.Header.Clone()
				r.Header.Del("Authorization")
			}
			return r
		}})
}
