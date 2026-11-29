package browserauth

import "net/http"

// HandlerOptions supplies the routing and shell callbacks specific to the host.
type HandlerOptions struct {
	BasePath   string
	Token      func() string
	PublicPath func(string) string
	WriteShell func(http.ResponseWriter, *http.Request, int, string, PageConfig)
	Bypass     func(*http.Request) bool
	Prepare    func(*http.Request) *http.Request
}

// NewHandler binds shared browser authentication to a Hub host.
func NewHandler(runtime *Runtime, opts HandlerOptions) *Handler {
	return &Handler{passkey: runtime, basePath: opts.BasePath, token: opts.Token,
		publicPath: opts.PublicPath, writeHubShell: opts.WriteShell, bypass: opts.Bypass, prepare: opts.Prepare}
}

// Runtime returns the authentication state shared by this handler's requests.
func (s *Handler) Runtime() *Runtime { return s.passkey }
