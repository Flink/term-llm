package proxy

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	demoIssuer       = "https://identity.example.org"
	demoResourceHost = "https://library.example.net"
	demoPath         = "/workspaces/a/mcp"
	demoResource     = demoResourceHost + demoPath
	demoMetadata     = demoResourceHost + "/.well-known/oauth-protected-resource" + demoPath
	demoClientID     = "sample-app"
	demoSecret       = "sample-secret"
)

type demoTransport func(*http.Request) (*http.Response, error)

func (f demoTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Translate only the two fixture origins. No DNS, proxy environment or fallback.
func demoLocalTransport(issuer, resource *httptest.Server) http.RoundTripper {
	return demoTransport(func(r *http.Request) (*http.Response, error) {
		var local *httptest.Server
		switch r.URL.Scheme + "://" + r.URL.Host {
		case demoIssuer:
			local = issuer
		case demoResourceHost:
			local = resource
		default:
			return nil, errors.New("non-fixture origin")
		}
		req := r.Clone(r.Context())
		req.URL.Host = local.Listener.Addr().String()
		req.Host = req.URL.Host
		return local.Client().Transport.RoundTrip(req)
	})
}

func demoJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

// The authorization code is single-use, bound to one callback and S256
// challenge. Only the token endpoint accepts confidential app credentials.
type demoAuthority struct {
	t                   *testing.T
	origin              string
	mu                  sync.Mutex
	callback, challenge string
	issued, refreshed   bool
	postAuth            bool
}

func (a *demoAuthority) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.Header.Get("Cookie") != "" || (r.URL.Path != "/token" && r.Header.Get("Authorization") != "") {
		a.t.Error("credentials leaked to issuer")
		w.WriteHeader(400)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /.well-known/oauth-authorization-server":
		authMethod := "client_secret_basic"
		if a.postAuth {
			authMethod = "client_secret_post"
		}
		demoJSON(w, map[string]any{
			"issuer": demoIssuer, "authorization_endpoint": demoIssuer + "/authorize", "token_endpoint": demoIssuer + "/token",
			"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{authMethod},
			"authorization_response_iss_parameter_supported": true, "scopes_supported": []string{"sample.read", "unrelated.write"},
		})
	case "GET /authorize":
		q := r.URL.Query()
		cb, err := url.Parse(q.Get("redirect_uri"))
		if err != nil || cb.Scheme+"://"+cb.Host != a.origin || !strings.HasPrefix(cb.Path, "/_proxy/mcp/") || !strings.HasSuffix(cb.Path, "/callback") || cb.RawQuery != "" || cb.Fragment != "" ||
			q.Get("response_type") != "code" || q.Get("client_id") != demoClientID || q.Has("client_secret") || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || q.Get("resource") != demoResource || q.Get("scope") != "sample.read" {
			a.t.Error("invalid authorization request (callback, scope, resource or PKCE)")
			w.WriteHeader(400)
			return
		}
		a.callback, a.challenge = cb.String(), q.Get("code_challenge")
		cb.RawQuery = url.Values{"code": {"single-use"}, "iss": {demoIssuer}, "state": {q.Get("state")}}.Encode()
		http.Redirect(w, r, cb.String(), http.StatusSeeOther)
	case "POST /token":
		a.token(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (a *demoAuthority) token(w http.ResponseWriter, r *http.Request) {
	id, secret, ok := r.BasicAuth()
	if a.postAuth {
		ok = r.Header.Get("Authorization") == "" && r.ParseForm() == nil
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if !ok || id != demoClientID || secret != demoSecret || r.ParseForm() != nil || r.PostForm.Get("resource") != demoResource || r.URL.RawQuery != "" {
		a.t.Error("wrong client authentication or token resource")
		w.WriteHeader(400)
		return
	}
	f := r.PostForm
	access, refresh := "access-first", "refresh-first"
	switch f.Get("grant_type") {
	case "authorization_code":
		verifier := f.Get("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		if a.issued || f.Get("code") != "single-use" || f.Get("redirect_uri") != a.callback || len(verifier) < 43 || base64.RawURLEncoding.EncodeToString(sum[:]) != a.challenge {
			a.t.Error("invalid code, redirect or PKCE verifier")
			w.WriteHeader(400)
			return
		}
		a.issued = true
	case "refresh_token":
		if !a.issued || a.refreshed || f.Get("refresh_token") != refresh {
			a.t.Error("invalid refresh")
			w.WriteHeader(400)
			return
		}
		a.refreshed = true
		access, refresh = "access-next", "refresh-next"
	default:
		a.t.Error("unexpected grant type")
		w.WriteHeader(400)
		return
	}
	demoJSON(w, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": 3600, "refresh_token": refresh, "scope": "sample.read"})
}

const demoEvent = ": pending\n\n"

type demoLibrary struct {
	upstreamSession atomic.Value
	holdNext        atomic.Bool
	streamDone      chan struct{}
	t               *testing.T
	sdk             http.Handler
	reads           atomic.Int32
	rejectFirst     atomic.Bool
}

func (d *demoLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Cookie") != "" || r.Header.Get("X-Api-Key") != "" || r.URL.RawQuery != "" {
		d.t.Error("unexpected credential or query at resource")
		w.WriteHeader(400)
		return
	}
	auth := r.Header.Get("Authorization")
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource" + demoPath:
		if auth != "" {
			d.t.Error("credential on discovery")
		}
		demoJSON(w, map[string]any{"resource": demoResource, "authorization_servers": []string{demoIssuer}, "scopes_supported": []string{"sample.read"}})
	case demoPath:
		if auth == "" || (auth == "Bearer access-first" && d.rejectFirst.Load()) {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+demoMetadata+`", scope="sample.read"`)
			w.WriteHeader(401)
			return
		}
		if auth != "Bearer access-first" && auth != "Bearer access-next" {
			d.t.Error("unexpected resource bearer")
			w.WriteHeader(401)
			return
		}
		if r.Method == "POST" && d.holdNext.Swap(false) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(demoEvent))
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
			close(d.streamDone)
			return
		}
		if session := r.Header.Get("Mcp-Session-Id"); session != "" {
			d.upstreamSession.Store(session)
		}
		d.sdk.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}
