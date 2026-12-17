package mcpbridge

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func liveOwner() Owner {
	return Owner{ID: "admin", Lock: func() (func(), bool) { return func() {}, true }}
}

// Simulate an admin and a cross-site callback. Only the Lax cookie is sent on
// the callback. Each submission back to the admin API uses the latest browser
// cookie, just as it would even from a stale tab.
func beginAttempt(t *testing.T, c *Controller, owner Owner) (*http.Request, *http.Request, input) {
	t.Helper()
	v, err := c.load("test")
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewRequest("POST", c.Origin+apiPath+"mcp/start", nil)
	rec := httptest.NewRecorder()
	result, err := c.start(rec, api, v, owner)
	if err != nil {
		t.Fatal(err)
	}
	auth := result.(map[string]any)
	u, err := url.Parse(auth["authorization_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	callback := httptest.NewRequest("GET", v.callback()+"?"+url.Values{"code": {"one"}, "iss": {v.Issuer}, "state": {u.Query().Get("state")}}.Encode(), nil)
	callback.URL.Scheme, callback.URL.Host = "", ""
	for _, cookie := range rec.Result().Cookies() {
		if !cookie.HttpOnly || !cookie.Secure || cookie.Domain != "" {
			t.Fatal("unsafe login cookie")
		}
		switch cookie.Name {
		case browserCookie:
			if cookie.SameSite != http.SameSiteStrictMode || cookie.Path != apiPath {
				t.Fatal("invalid browser binding")
			}
			api.AddCookie(cookie)
		case flowCookie:
			if cookie.SameSite != http.SameSiteLaxMode || cookie.Path != v.callbackPath() {
				t.Fatal("invalid callback binding")
			}
			callback.AddCookie(cookie)
		}
	}
	return api, callback, input{ID: v.id, Version: auth["version"].(int64), Account: "reviewed"}
}
func callbackStatus(c *Controller, r *http.Request) int {
	rec := httptest.NewRecorder()
	c.Serve(rec, r)
	return rec.Code
}
func TestReviewBoundToSpecificAttempt(t *testing.T) {
	c, b := connectedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"candidate","token_type":"Bearer","refresh_token":"renewable","expires_in":3600}`))
	})
	owner := liveOwner()
	api, cb, first := beginAttempt(t, c, owner)
	for _, bad := range []string{"state", "iss", "code", "error", "cookie"} {
		r := cb.Clone(t.Context())
		q := r.URL.Query()
		switch bad {
		case "state", "iss":
			q.Set(bad, "wrong")
		case "cookie":
			r.Header.Del("Cookie")
		default:
			q.Add(bad, "another")
		}
		r.URL.RawQuery = q.Encode()
		if got := callbackStatus(c, r); got != 400 {
			t.Fatalf("%s: %d", bad, got)
		}
	}
	if callbackStatus(c, cb) != 303 || callbackStatus(c, cb) != 400 {
		t.Fatal("callback must be single use")
	}
	if err := c.cancelAttempt(httptest.NewRecorder(), api, first, owner); err != nil {
		t.Fatal(err)
	}
	api, cb, second := beginAttempt(t, c, owner)
	if callbackStatus(c, cb) != 303 {
		t.Fatal("second callback failed")
	}
	for _, action := range []string{"confirm", "cancel"} {
		if _, err := c.run(httptest.NewRecorder(), api, action, first, owner); !errors.Is(err, conflict) {
			t.Fatalf("stale %s: %v", action, err)
		}
	}
	if !c.valid(b) {
		t.Fatal("stale tab cleared existing approval")
	}
	if _, err := c.run(httptest.NewRecorder(), api, "confirm", second, owner); err != nil {
		t.Fatal(err)
	}
	if c.valid(b) {
		t.Fatal("approval survived sign-in replacement")
	}
}

// Restarting sign-in, from the same tab or a browser that lost its review
// cookie, replaces the abandoned attempt instead of waiting for it to expire.
func TestRestartSupersedesPendingAttempt(t *testing.T) {
	c, _ := connectedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"candidate","token_type":"Bearer","refresh_token":"renewable","expires_in":3600}`))
	})
	owner := liveOwner()
	sameTab, firstCallback, first := beginAttempt(t, c, owner)
	v, err := c.load("test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.start(httptest.NewRecorder(), sameTab, v, owner); err != nil {
		t.Fatalf("same tab restart: %v", err)
	}
	api, cb, latest := beginAttempt(t, c, owner)
	if callbackStatus(c, firstCallback) != 400 {
		t.Fatal("superseded callback accepted")
	}
	if callbackStatus(c, cb) != 303 {
		t.Fatal("latest callback failed")
	}
	if _, err := c.run(httptest.NewRecorder(), api, "confirm", first, owner); !errors.Is(err, conflict) {
		t.Fatalf("superseded confirm: %v", err)
	}
	if _, err := c.run(httptest.NewRecorder(), api, "confirm", latest, owner); err != nil {
		t.Fatal(err)
	}
}
func TestLoginOwnerRevoked(t *testing.T) {
	c, _ := connectedFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("exchanged after logout") })
	owner := liveOwner()
	owner.Lock = func() (func(), bool) { return func() {}, false }
	_, cb, _ := beginAttempt(t, c, owner)
	if callbackStatus(c, cb) != 400 {
		t.Fatal("callback accepted after logout")
	}
}
func TestBlockedDraftAndInterruptedRefreshRecovery(t *testing.T) {
	c, b := connectedFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected network operation") })
	draft, err := c.draft(t.Context(), input{ID: "second", Label: "Same resource"}, testMetadata("client_secret_basic"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.load(draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.blockChanged(t.Context(), v); err == nil {
		t.Fatal("changed metadata accepted")
	}
	active, err := c.load(b.Server)
	if err != nil {
		t.Fatal(err)
	}
	active.Refreshing = true
	if err := c.Write(context.Background(), func(tx *sql.Tx) error { return save(tx, active, false) }); err != nil {
		t.Fatal(err)
	}
	c.Close()
	fresh, err := Open(c.Host, 0, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	views, err := fresh.Views()
	if err != nil || len(views) != 2 || views[0].BlockedReason != "metadata_changed" || views[1].Status != "reconnect" {
		t.Fatalf("recovery: %v, %v", views, err)
	}
	if fresh.valid(b) {
		t.Fatal("interrupted token rotation left authority live")
	}
	if _, err := fresh.DB.Exec("UPDATE mcp_servers SET secret=NULL WHERE id='test'"); err != nil {
		t.Fatal(err)
	}
	if err := fresh.recover(); err == nil {
		t.Fatal("lost registered secret was treated as a draft")
	}
}
