package mcpbridge

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const (
	browserCookie = "tlp_mcp_review"
	flowCookie    = "tlp_mcp_callback"
	apiPath       = "/_proxy/api/"
	landing       = "/_proxy/mcp/complete"
)

type attempt struct {
	owner                Owner
	id, registration     string
	version              int64
	browser, flow, state [32]byte
	verifier             string
	expires              time.Time
	timer                *time.Timer
	consumed             bool
	candidate            *Token
	problem              string
}

func setBinding(w http.ResponseWriter, name, value, path string, age int, mode http.SameSite) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: path, MaxAge: age, Secure: true, HttpOnly: true, SameSite: mode})
}
func cookieHash(r *http.Request, name string) [32]byte {
	cookies := r.CookiesNamed(name)
	if len(cookies) != 1 || cookies[0].Value == "" {
		return [32]byte{}
	}
	return sha256.Sum256([]byte(cookies[0].Value))
}
func (c *Controller) drop(reg string) {
	if a := c.attempts[reg]; a != nil {
		a.timer.Stop()
		delete(c.attempts, reg)
	}
}
func (c *Controller) expire(a *attempt, ttl time.Duration) {
	if a.timer != nil {
		a.timer.Stop()
	}
	a.expires = time.Now().Add(ttl)
	a.timer = time.AfterFunc(ttl, func() {
		c.Mu.Lock()
		defer c.Mu.Unlock()
		if c.attempts[a.registration] == a && !time.Now().Before(a.expires) {
			c.drop(a.registration)
		}
	})
}
func (c *Controller) find(r *http.Request, owner Owner) *attempt {
	hash := cookieHash(r, browserCookie)
	for _, a := range c.attempts {
		if a.browser == hash && a.owner.ID == owner.ID && time.Now().Before(a.expires) {
			return a
		}
	}
	return nil
}
func (c *Controller) start(w http.ResponseWriter, r *http.Request, v server, owner Owner) (any, error) {
	if v.Refreshing {
		return nil, conflict
	}
	// A new sign-in supersedes this browser's attempt (its single review cookie
	// is about to be replaced) and any attempt on the same registration, such
	// as one abandoned in a closed popup or another tab. The superseded
	// attempt's callback fails its state check and its review fails the version
	// check below, so replacement never needs an arbitrary wait.
	if old := c.find(r, owner); old != nil {
		c.drop(old.registration)
	}
	c.drop(v.registration)
	if len(c.attempts) >= 32 {
		return nil, problem{409, "Too many sign-ins are pending. Try again in a few minutes."}
	}
	state, browser, flow := newID(), newID(), newID()
	verifier := oauth2.GenerateVerifier()
	auth, err := AuthorizationURL(v.Metadata, v.ClientID, v.callback(), state, verifier)
	if err != nil {
		return nil, invalid
	}
	// Advance a durable review revision for every attempt, even a repeated
	// login to the same registration. Tabs share cookies; a stale tab must not
	// be able to confirm or cancel the newer candidate using the new cookie.
	if err := c.Write(r.Context(), func(tx *sql.Tx) error { return save(tx, v, true) }); err != nil {
		return nil, err
	}
	v.version++
	a := &attempt{owner: owner, id: v.id, registration: v.registration, version: v.version, browser: sha256.Sum256([]byte(browser)), flow: sha256.Sum256([]byte(flow)), state: sha256.Sum256([]byte(state)), verifier: verifier}
	c.attempts[v.registration] = a
	c.expire(a, 10*time.Minute)
	setBinding(w, browserCookie, browser, apiPath, 900, http.SameSiteStrictMode)
	setBinding(w, flowCookie, flow, v.callbackPath(), 600, http.SameSiteLaxMode)
	return map[string]any{"authorization_url": auth, "version": v.version}, nil
}
func (c *Controller) pending(r *http.Request, owner Owner) any {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	a := c.find(r, owner)
	if a == nil {
		// Say when this admin has a live attempt that another browser cookie
		// owns, so a tab that lost its review cookie doesn't silently revert.
		for _, other := range c.attempts {
			if other.owner.ID == owner.ID && time.Now().Before(other.expires) {
				log.Printf("proxy mcp: %s sign-in pending, but none of the %d review cookies this browser sent matches it", other.id, len(r.CookiesNamed(browserCookie)))
				return map[string]any{"status": "none", "id": other.id, "elsewhere": true}
			}
		}
		if len(c.attempts) != 0 {
			log.Printf("proxy mcp: %d sign-ins pending, none for this admin session", len(c.attempts))
		}
		return map[string]string{"status": "none"}
	}
	result := map[string]any{"id": a.id, "version": a.version, "status": "waiting"}
	v, err := c.load(a.id)
	switch {
	case err != nil || v.version != a.version || v.registration != a.registration:
		c.drop(a.registration)
		result["status"] = "error"
		result["error"] = conflict.message
	case a.problem != "":
		result["status"] = "error"
		result["error"] = a.problem
	case a.candidate != nil:
		result["status"] = "review"
		result["scope"] = a.candidate.Scope
	}
	return result
}
func (c *Controller) cancelAttempt(w http.ResponseWriter, r *http.Request, in input, owner Owner) error {
	a := c.find(r, owner)
	if a == nil || a.id != in.ID || a.version != in.Version {
		return conflict
	}
	c.drop(a.registration)
	setBinding(w, browserCookie, "", apiPath, -1, http.SameSiteStrictMode)
	return nil
}
func (c *Controller) confirm(w http.ResponseWriter, r *http.Request, v server, in input, owner Owner) error {
	a := c.find(r, owner)
	if a == nil || a.registration != v.registration || a.candidate == nil || a.version != in.Version {
		return conflict
	}
	if !labelOK(in.Account) {
		return problem{400, "Enter an account label (1–80 characters)."}
	}
	c.drop(v.registration)
	setBinding(w, browserCookie, "", apiPath, -1, http.SameSiteStrictMode)
	if a.version != v.version || !time.Now().Before(a.candidate.Expiry) {
		return conflict
	}
	v.Epoch = newID()
	v.LastRefresh = 0
	v.Refreshing = false
	v.Account = strings.TrimSpace(in.Account)
	if err := c.setToken(&v, *a.candidate); err != nil {
		return err
	}
	if err := c.Write(r.Context(), func(tx *sql.Tx) error {
		if err := clearApprovals(tx, v); err != nil {
			return err
		}
		return save(tx, v, true)
	}); err != nil {
		return err
	}
	c.forward.Cancel(v.id, "")
	return nil
}

// Callback outcomes. The landing page receives only one of these fixed
// results, never a code, state, error text or return URL.
const (
	resultReview   = "review"
	resultError    = "error"
	resultDeclined = "declined"
	resultLost     = "lost"
)

var landingPages = map[string][2]string{
	"":             {"Return to Bridge", "Check the sign-in result in the original tab. You can close this window."},
	resultReview:   {"Sign-in received", "Return to the original Bridge tab to review and confirm it within 5 minutes. If that tab does not show the review, reload it. You can close this window."},
	resultError:    {"Sign-in not completed", "Bridge could not use this sign-in. The server's Connection tab in the original Bridge tab explains why; reload it if it does not. You can close this window."},
	resultDeclined: {"Authorization declined", "No changes were made. Start sign-in again from Bridge when ready. You can close this window."},
	resultLost:     {"Sign-in expired", "Bridge discarded this sign-in: it expired, a newer sign-in replaced it, or the Bridge admin session ended. Start sign-in again from Bridge."},
}

func writeLanding(w http.ResponseWriter, status int, result string) {
	page := landingPages[result]
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	io.WriteString(w, `<!doctype html><meta name="viewport" content="width=device-width"><title>Bridge sign-in</title><h1>`+page[0]+`</h1><p>`+page[1]+`</p><a href="/_proxy/?tab=routes">Return to Providers</a>`)
}

// This is not an admin endpoint: a cross-site GET will not carry the Strict
// admin cookie. The landing page never gets a code, state or return URL.
func (c *Controller) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	if r.Method != "GET" || len(r.URL.RawQuery) > 16<<10 {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == landing {
		result, ok := strings.CutPrefix(r.URL.RawQuery, "result=")
		if r.URL.RawQuery == "" {
			result, ok = "", true
		}
		if _, known := landingPages[result]; !ok || !known {
			http.NotFound(w, r)
			return
		}
		writeLanding(w, 200, result)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !validResponse(q) {
		http.Error(w, "invalid authorization response", 400)
		return
	}
	a, v, creds, reason := c.consume(r, q)
	if reason != "" {
		// Keep the specific reason in the operator log; anyone can reach this URL.
		log.Printf("proxy mcp: sign-in callback for registration %s rejected: %s", v.registration, reason)
		writeLanding(w, 400, resultLost)
		return
	}
	setBinding(w, flowCookie, "", v.callbackPath(), -1, http.SameSiteLaxMode)
	result := resultDeclined
	if !q.Has("error") {
		ctx, cancel := context.WithTimeout(c.ctx, 20*time.Second)
		defer cancel()
		token, err := Exchange(ctx, c.Client, v.Metadata, creds, v.callback(), q.Get("code"), a.verifier)
		if err != nil {
			// Exchange errors are already sanitized of secrets and upstream bodies.
			log.Printf("proxy mcp: %s token exchange failed: %v", v.id, err)
		}
		result = c.review(a, token, err)
	}
	w.Header().Set("Location", landing+"?result="+result)
	w.WriteHeader(303)
}
func validResponse(q url.Values) bool {
	for _, vals := range q {
		if len(vals) != 1 {
			return false
		}
	}
	return q.Get("state") != "" && q.Has("code") != q.Has("error") && (q.Get("code") != "" || q.Get("error") != "")
}

// consume returns a non-empty reason, for the operator log only, when the
// callback does not belong to a live attempt.
func (c *Controller) consume(r *http.Request, q url.Values) (*attempt, server, Credentials, string) {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	reg := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/_proxy/mcp/"), "/callback")
	unknown := server{registration: reg}
	a := c.attempts[reg]
	switch {
	case a == nil:
		return nil, unknown, Credentials{}, "no pending sign-in (expired, replaced or Bridge restarted)"
	case a.consumed:
		return nil, unknown, Credentials{}, "callback already used"
	case !time.Now().Before(a.expires):
		return nil, unknown, Credentials{}, "sign-in expired"
	case cookieHash(r, flowCookie) != a.flow:
		return nil, unknown, Credentials{}, "callback cookie missing or from another sign-in"
	case sha256.Sum256([]byte(q.Get("state"))) != a.state:
		return nil, unknown, Credentials{}, "state does not match"
	}
	v, err := c.load(a.id)
	if err != nil || v.registration != reg || v.version != a.version || r.URL.Path != v.callbackPath() {
		return nil, unknown, Credentials{}, "server changed during sign-in"
	}
	if (v.RequireIssuer || q.Has("iss")) && q.Get("iss") != v.Issuer {
		return nil, v, Credentials{}, "issuer does not match"
	}
	unlock, valid := a.owner.Lock()
	defer unlock()
	if !valid {
		c.drop(reg)
		return nil, v, Credentials{}, "admin session ended"
	}
	a.consumed = true
	if q.Has("error") {
		a.problem = "Authorization declined. Start sign-in again when ready."
		return a, v, Credentials{}, ""
	}
	creds, err := c.credentials(v)
	if err != nil {
		c.drop(reg)
		return nil, v, Credentials{}, "client secret unavailable"
	}
	return a, v, creds, ""
}

// review records the exchange result for the browser's review and returns
// the callback outcome shown on the landing page.
func (c *Controller) review(a *attempt, t Token, exchangeErr error) string {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	if c.attempts[a.registration] != a {
		log.Printf("proxy mcp: %s sign-in replaced during token exchange", a.id)
		return resultLost
	}
	unlock, valid := a.owner.Lock()
	defer unlock()
	if !valid || !time.Now().Before(a.expires) {
		c.drop(a.registration)
		log.Printf("proxy mcp: %s sign-in discarded after token exchange: admin session ended or sign-in expired", a.id)
		return resultLost
	}
	c.expire(a, 5*time.Minute)
	switch {
	case errors.Is(exchangeErr, ErrInvalidClient):
		a.problem = "The authorization server rejected the app credentials. Check the client ID and replace the secret."
	case exchangeErr != nil || t.RefreshToken == "" || !time.Now().Before(t.Expiry):
		a.problem = "Could not obtain a renewable sign-in. Check the app permissions and try again."
	default:
		a.candidate = &t
		return resultReview
	}
	return resultError
}
