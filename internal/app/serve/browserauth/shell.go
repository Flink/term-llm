package browserauth

import (
	"encoding/json"
	"net/http"
	"net/url"

	apphub "github.com/term-llm/term-llm/internal/app/serve/hub"
	"github.com/term-llm/term-llm/internal/app/serve/uiasset"
	"github.com/term-llm/term-llm/internal/serveui"
)

type PageConfig struct {
	CacheScope          string             `json:"cacheScope,omitempty"`
	CacheDisplayAllowed bool               `json:"cacheDisplayAllowed"`
	Page                string             `json:"page"`
	AuthMode            string             `json:"authMode"`
	BasePath            string             `json:"basePath"`
	CanAddNodes         bool               `json:"canAddNodes"`
	PasskeyAuth         bool               `json:"passkeyAuth"`
	InvalidToken        bool               `json:"invalidToken"`
	FormAction          string             `json:"formAction"`
	Passkey             *PasskeyPageConfig `json:"passkey,omitempty"`
}

type PasskeyPageConfig struct {
	Mode        string `json:"mode"`
	Title       string `json:"title"`
	Heading     string `json:"heading"`
	Description string `json:"description"`
	Button      string `json:"button"`
	NeedsCode   bool   `json:"needsCode"`
	NeedsName   bool   `json:"needsName"`
	DefaultName string `json:"defaultName"`
	Challenge   string `json:"challenge,omitempty"`
	// Origin is the configured WebAuthn origin. Passkeys and session cookies
	// only work there, so the page steers other origins (e.g. 127.0.0.1 for
	// localhost) to it instead of failing the ceremony's origin check.
	Origin string `json:"origin,omitempty"`
}

func WriteShell(w http.ResponseWriter, r *http.Request, status int, title string, config PageConfig) {
	publicPath := func(p string) string { return config.BasePath + p }
	encoded, err := json.Marshal(config)
	if err != nil {
		http.Error(w, "could not encode Hub configuration", http.StatusInternalServerError)
		return
	}
	view := apphub.ShellView{
		Title:        title,
		StyleURL:     publicPath("/dist/hub.css") + "?v=" + url.QueryEscape(serveui.HubAssetVersion()),
		ScriptURL:    publicPath("/dist/hub.js") + "?v=" + url.QueryEscape(serveui.HubAssetVersion()),
		ConfigJSON:   string(encoded),
		Dashboard:    config.Page == "dashboard",
		BearerLogin:  config.Page == "bearer-login",
		InvalidToken: config.InvalidToken,
		FormAction:   config.FormAction,
	}
	body := apphub.RenderShell(view)
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Referrer-Policy", "no-referrer")
	csp := "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	if config.Page == "dashboard" {
		csp += "; img-src 'self' data: http: https:"
	}
	header.Set("Content-Security-Policy", csp)
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(body))
	}
}

func HandleAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var name, contentType, cacheControl string
	switch r.URL.Path {
	case "/dist/hub.js":
		name = "dist/hub.js"
		contentType = "text/javascript; charset=utf-8"
		cacheControl = "no-cache"
	case "/dist/hub.css":
		name = "dist/hub.css"
		contentType = "text/css; charset=utf-8"
		cacheControl = "no-cache"
	default:
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("v") == serveui.HubAssetVersion() {
		cacheControl = "public, max-age=31536000, immutable"
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !uiasset.ServeEmbeddedAsset(w, r, name, contentType, cacheControl) {
		http.NotFound(w, r)
	}
}
