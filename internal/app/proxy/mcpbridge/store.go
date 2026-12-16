package mcpbridge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/term-llm/term-llm/internal/app/proxy/routeconfig"
	"github.com/term-llm/term-llm/internal/app/proxy/secretbox"
)

// An MCP assignment is deliberately NOT a generic route grant. Neither a
// profile change nor a bulk grants update can create, transfer or restore one.
// Proxy databases historically don't enable foreign keys, so enforce revocation
// even for non-HTTP writers with a trigger; deletion also explicitly clears rows.
const SchemaV15 = `
CREATE TABLE mcp_servers (
 id TEXT PRIMARY KEY, registration TEXT UNIQUE NOT NULL, version INTEGER NOT NULL,
 data TEXT NOT NULL, secret BLOB, token BLOB
);
CREATE TABLE mcp_approvals (
 registration TEXT NOT NULL REFERENCES mcp_servers(registration),
 caller TEXT NOT NULL REFERENCES callers(id), epoch TEXT NOT NULL,
 authority TEXT NOT NULL, approval TEXT UNIQUE NOT NULL, PRIMARY KEY(registration,caller)
);
CREATE TRIGGER mcp_revoke AFTER UPDATE OF revoked ON callers WHEN NEW.revoked != 0 BEGIN
 UPDATE mcp_servers SET version=version+1 WHERE registration IN
 (SELECT registration FROM mcp_approvals WHERE caller=NEW.id);
 DELETE FROM mcp_approvals WHERE caller=NEW.id;
END;
`

// Only View crosses the admin API boundary. No token fields, including expiry,
// are read from untrusted provider output when rendering a server's identity.
type View struct {
	Metadata
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Version       int64    `json:"version"`
	Callback      string   `json:"callback"`
	ClientURL     string   `json:"client_url"`
	ClientID      string   `json:"client_id"`
	Account       string   `json:"account"`
	Granted       string   `json:"scope"`
	Status        string   `json:"status"`
	BlockedReason string   `json:"blocked_reason,omitempty"`
	Paused        bool     `json:"paused"`
	Approved      []string `json:"approved"`
}

type server struct {
	Metadata
	Origin, Label, ClientID, Account, Granted, Status string
	Paused, Refreshing, Rejected                      bool
	Generation, Epoch                                 string
	Revision                                          int64
	LastRefresh, RetryAfter                           int64
	id, registration                                  string
	version                                           int64
	secret, token                                     []byte
}

func (v server) callbackPath() string { return "/_proxy/mcp/" + v.registration + "/callback" }
func (v server) callback() string     { return v.Origin + v.callbackPath() }
func (v server) mount() string        { return "/mcp/" + v.id + "/" }
func (v server) ready(origin string) bool {
	return v.Status == "connected" && !v.Paused && v.Origin == origin
}
func (v server) view(origin string) View {
	status, reason := v.Status, ""
	if v.Origin != origin {
		status, reason = "blocked", "origin_changed"
	} else if status == "blocked" {
		reason = "metadata_changed"
	}
	return View{Metadata: v.Metadata, ID: v.id, Label: v.Label, Version: v.version, Callback: v.callback(), ClientURL: v.Origin + v.mount(), ClientID: v.ClientID, Account: v.Account, Granted: v.Granted, Status: status, BlockedReason: reason, Paused: v.Paused, Approved: []string{}}
}

// A new advertised scope is not a change of destination. Keep asking for
// the reviewed scopes and only strengthen issuer verification on rediscovery.
func (m Metadata) destinations() Metadata {
	m.Scope = ""
	m.RequireIssuer = false
	return m
}

func (v server) authority() string {
	data, _ := json.Marshal([]any{v.registration, v.mount(), v.Origin, v.Metadata.destinations(), v.ClientID})
	return fmt.Sprintf("mcp:%x", sha256.Sum256(data))
}
func (v server) secretKey() string { return v.authority() + ":secret:" + v.Generation }
func (v server) tokenKey() string {
	return fmt.Sprintf("%s:token:%s:%d", v.authority(), v.Epoch, v.Revision)
}
func (c *Controller) credentials(v server) (Credentials, error) {
	secret, err := c.Box.Open(v.secretKey(), secretbox.FormatJSON, v.secret)
	return Credentials{ClientID: v.ClientID, ClientSecret: secret}, err
}
func (c *Controller) token(v server) (Token, error) {
	data, err := c.Box.Open(v.tokenKey(), secretbox.FormatJSON, v.token)
	if err != nil {
		return Token{}, err
	}
	var t Token
	err = json.Unmarshal([]byte(data), &t)
	return t, err
}
func (c *Controller) setToken(v *server, t Token) error {
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	v.Revision++
	v.Granted = t.Scope
	v.Status = "connected"
	v.Rejected = false
	v.RetryAfter = 0
	v.token, err = c.Box.Seal(v.tokenKey(), secretbox.FormatJSON, string(data))
	return err
}

// Bump the visible version on operator changes, approval changes and changes
// of health. A normal token rotation doesn't invalidate an open review.
func save(tx *sql.Tx, v server, bump bool) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE mcp_servers SET version=version+?, data=?,secret=?,token=? WHERE registration=? AND version=?`, bump, string(data), v.secret, v.token, v.registration, v.version)
	return changed(res, err)
}
func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return conflict
	}
	return nil
}
func (c *Controller) load(id string) (server, error) {
	v := server{id: id}
	var data string
	err := c.DB.QueryRow("SELECT registration,version,data,secret,token FROM mcp_servers WHERE id=?", id).Scan(&v.registration, &v.version, &data, &v.secret, &v.token)
	if err != nil {
		return v, err
	}
	err = c.decode(&v, data)
	return v, err
}

func (c *Controller) decode(v *server, data string) error {
	err := json.Unmarshal([]byte(data), v)
	// A durable fence without a live flight means the result could not be
	// saved. Never use that token or require a restart to begin recovery.
	if v.Refreshing && c.flights[v.Epoch] == nil && c.ctx != nil {
		v.Refreshing = false
		if v.Status != "blocked" {
			v.Status = "reconnect"
		}
	}
	return err
}
func (c *Controller) ids() ([]string, error) {
	rows, err := c.DB.Query("SELECT id FROM mcp_servers ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (c *Controller) recover() error {
	ids, err := c.ids()
	if err != nil {
		return err
	}
	if len(ids) > 0 && c.FileMode {
		return errors.New("cannot use --config with stored MCP providers; use database-managed mode")
	}
	for _, id := range ids {
		v, err := c.load(id)
		if err != nil {
			return err
		}
		// Metadata drift can block a draft before the operator registers it.
		if v.Generation != "" || len(v.secret) != 0 || v.ClientID != "" || v.Status != "draft" && v.Status != "blocked" {
			if _, err := c.credentials(v); err != nil {
				return errors.New("cannot decrypt MCP registration")
			}
		}
		if v.Epoch != "" {
			if _, err := c.token(v); err != nil {
				return errors.New("cannot decrypt MCP connection")
			}
		}
		if v.Refreshing {
			if v.Status != "blocked" {
				v.Status = "reconnect"
			}
			v.Refreshing = false
			if err := c.Write(context.Background(), func(tx *sql.Tx) error { return save(tx, v, true) }); err != nil {
				return err
			}
		}
	}
	c.present.Store(len(ids) > 0)
	return nil
}

// Views runs under the proxy snapshot lock, projecting only current bindings.
func (c *Controller) Views() ([]View, error) {
	out := []View{}
	if !c.Present() {
		return out, nil
	}
	ids, err := c.ids()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		v, err := c.load(id)
		if err != nil {
			return nil, err
		}
		view := v.view(c.Origin)
		rows, err := c.DB.Query(`SELECT a.caller FROM mcp_approvals a JOIN callers b ON a.caller=b.id WHERE b.revoked=0 AND a.registration=? AND a.epoch=? AND a.authority=? ORDER BY a.caller`, v.registration, v.Epoch, v.authority())
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var caller string
			if err := rows.Scan(&caller); err != nil {
				rows.Close()
				return nil, err
			}
			view.Approved = append(view.Approved, caller)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		out = append(out, view)
	}
	return out, nil
}
func (c *Controller) Present() bool { return c != nil && c.present.Load() }
func (c *Controller) Unavailable() string {
	if c.FileMode {
		return "MCP providers require database-managed mode (without --config)."
	}
	if _, err := validateCallbackURL(c.Origin + "/_proxy/mcp/"); err != nil {
		return "Set a public HTTPS --public-url before adding an MCP server."
	}
	return ""
}

func (c *Controller) Validate(cfg routeconfig.Config, adding string) error {
	if !c.Present() && adding == "" {
		return nil
	}
	ids, err := c.ids()
	if err != nil {
		return errors.New("MCP configuration unavailable")
	}
	if adding != "" {
		ids = append(ids, adding)
	}
	if len(ids)+len(cfg.Routes) > 128 {
		return errors.New("at most 128 routes including MCP drafts")
	}
	used := map[string]bool{}
	for name := range cfg.Providers {
		used[name] = true
	}
	for _, r := range cfg.Routes {
		used[r.Name] = true
		if strings.HasPrefix(r.LocalPrefix, "/mcp/") || strings.HasPrefix("/mcp/", r.LocalPrefix) {
			return errors.New("the /mcp/ prefix cannot be shared with other routes")
		}
	}
	for _, id := range ids {
		if used[id] {
			return errors.New("provider or route ID already in use")
		}
		used[id] = true
	}
	return nil
}

func newID() string { return rand.Text() }
