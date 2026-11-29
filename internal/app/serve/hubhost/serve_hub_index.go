package hubhost

import (
	"net/http"

	"github.com/term-llm/term-llm/internal/app/serve/browserauth"
)

func (s *hubServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	authMode := s.authMode
	if authMode != "passkey" {
		if s.requireAuth {
			authMode = "bearer"
		} else {
			authMode = "none"
		}
	}
	s.writeHubShell(w, r, http.StatusOK, "Hub - term-llm", browserauth.PageConfig{
		// Unlike the chat bearer shell, the Hub dashboard is gated by auth:
		// bearer navigation requires the Hub token cookie (or Authorization),
		// passkey navigation requires a session; none grants access outright.
		CacheScope:          s.hubCacheScope(authMode),
		CacheDisplayAllowed: true,
		Page:                "dashboard",
		AuthMode:            authMode,
		BasePath:            s.basePath,
		CanAddNodes:         s.store != nil,
		PasskeyAuth:         s.passkey != nil,
		InvalidToken:        false,
		FormAction:          s.publicPath("/"),
	})
}

func (s *hubServer) writeHubShell(w http.ResponseWriter, r *http.Request, status int, title string, config browserauth.PageConfig) {
	browserauth.WriteShell(w, r, status, title, config)
}

func (s *hubServer) handleHubAsset(w http.ResponseWriter, r *http.Request) {
	browserauth.HandleAsset(w, r)
}
