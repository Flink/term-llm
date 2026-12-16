package mcpbridge

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/term-llm/term-llm/internal/app/proxy/providerplan"
	"github.com/term-llm/term-llm/internal/app/proxy/secretbox"
)

type input struct {
	ID           string `json:"id"`
	Version      int64  `json:"version"`
	URL          string `json:"url"`
	Label        string `json:"label"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Account      string `json:"account"`
	Caller       string `json:"caller"`
	Name         string `json:"name"`
	Paused       *bool  `json:"paused"`
}
type problem struct {
	status  int
	message string
}

func (p problem) Error() string { return p.message }

var conflict = problem{409, "MCP provider or access changed. Reload and review the current settings."}
var unavailable = problem{503, "MCP connection unavailable. Check the connection before retrying."}
var invalid = problem{400, "Check the MCP provider settings and try again."}

func labelOK(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 80 && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Admin runs only after the host's session, origin and CSRF checks. Never
// serialize a raw SQL, network or OAuth error into an operator response.
func (c *Controller) Admin(w http.ResponseWriter, r *http.Request, action string, owner Owner) {
	req, done, ok := c.begin(r)
	if !ok {
		http.Error(w, "proxy stopping", 503)
		return
	}
	defer done()
	var in input
	if action == "pending" && r.Method == "GET" {
		c.Reply(w, 200, c.pending(req, owner))
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	if !c.ReadJSON(w, r, &in, 32<<10) {
		return
	}
	result, err := c.run(w, req, action, in, owner)
	if err != nil {
		var p problem
		if !errors.As(err, &p) {
			p = problem{503, "MCP operation failed. Reload to check the saved state."}
		}
		c.Reply(w, p.status, map[string]string{"error": p.message})
		return
	}
	if result == nil {
		result = struct{}{}
	}
	c.Reply(w, 200, result)
}

func (c *Controller) run(w http.ResponseWriter, r *http.Request, action string, in input, owner Owner) (any, error) {
	if !providerplan.Slug.MatchString(in.ID) {
		return nil, invalid
	}
	if reason := c.Unavailable(); reason != "" && action != "delete" {
		return nil, problem{409, reason}
	}
	if action == "test" || action == "refresh" {
		return c.check(r.Context(), action, in)
	}
	var pins Metadata
	if action == "draft" || action == "register" || action == "start" {
		var err error
		pins, err = c.discover(r.Context(), action, in)
		if err != nil {
			return nil, err
		}
	}
	c.Mu.Lock()
	defer c.Mu.Unlock()
	unlock, valid := owner.Lock()
	defer unlock()
	if !valid || r.Context().Err() != nil {
		return nil, problem{403, "Admin session expired"}
	}
	if action == "draft" {
		return c.draft(r.Context(), in, pins)
	}
	if action == "cancel" {
		return nil, c.cancelAttempt(w, r, in, owner)
	}
	v, err := c.current(in)
	if err != nil {
		if action == "confirm" {
			_ = c.cancelAttempt(w, r, in, owner)
		}
		return nil, err
	}
	if action == "start" || action == "register" {
		if v.Metadata.destinations() != pins.destinations() {
			return nil, c.blockChanged(r.Context(), v)
		}
		v.RequireIssuer = v.RequireIssuer || pins.RequireIssuer
	}
	if v.Origin != c.Origin || v.Status == "blocked" {
		if action != "delete" && action != "disconnect" && action != "remove" {
			return nil, conflict
		}
	}
	switch action {
	case "start":
		return c.start(w, r, v, owner)
	case "confirm":
		return nil, c.confirm(w, r, v, in, owner)
	case "approve", "remove":
		return c.access(r.Context(), action, v, in)
	default:
		return nil, c.edit(r.Context(), action, v, in)
	}
}

func (c *Controller) current(in input) (server, error) {
	v, err := c.load(in.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && v.version != in.Version {
		return v, conflict
	}
	return v, err
}
func (c *Controller) discover(ctx context.Context, action string, in input) (Metadata, error) {
	resource := in.URL
	c.Mu.RLock()
	if action == "draft" {
		err := c.Validate(c.Config(), in.ID)
		c.Mu.RUnlock()
		if err != nil {
			return Metadata{}, problem{409, err.Error()}
		}
		if !labelOK(in.Label) {
			return Metadata{}, invalid
		}
	} else {
		v, err := c.current(in)
		c.Mu.RUnlock()
		if err != nil {
			return Metadata{}, err
		}
		if v.Origin != c.Origin || v.Status == "blocked" || (action == "register") != (v.Status == "draft") {
			return Metadata{}, conflict
		}
		resource = v.Resource
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	m, err := Discover(ctx, c.Client, resource)
	if err != nil {
		return m, problem{400, err.Error()}
	}
	return m, nil
}
func (c *Controller) blockChanged(ctx context.Context, v server) error {
	v.Status = "blocked"
	if err := c.Write(ctx, func(tx *sql.Tx) error { return save(tx, v, true) }); err != nil {
		return err
	}
	c.drop(v.registration)
	c.forward.Cancel(v.id, "")
	return problem{409, "OAuth destinations or capabilities changed. Review the server and create a new registration."}
}
func (c *Controller) draft(ctx context.Context, in input, m Metadata) (View, error) {
	if err := c.Lease.Exclusive(); err != nil {
		return View{}, problem{409, "MCP requires exclusive ownership. Stop other Bridge processes using this directory."}
	}
	if err := c.Validate(c.Config(), in.ID); err != nil {
		return View{}, problem{409, err.Error()}
	}
	// Independent, JS-safe initial revisions prevent a stale tab from mutating a
	// deleted and recreated registration with the same operator-chosen ID.
	var b [8]byte
	rand.Read(b[:])
	v := server{Metadata: m, Origin: c.Origin, id: in.ID, registration: newID(), version: int64(binary.BigEndian.Uint64(b[:])>>12) + 1, Label: strings.TrimSpace(in.Label), Status: "draft"}
	data, err := json.Marshal(v)
	if err != nil {
		return View{}, err
	}
	err = c.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO mcp_servers(id,registration,version,data) VALUES(?,?,?,?)", v.id, v.registration, v.version, string(data))
		return err
	})
	if err == nil {
		c.present.Store(true)
	}
	return v.view(c.Origin), err
}
func (c *Controller) edit(ctx context.Context, action string, v server, in input) error {
	switch action {
	case "register", "rotate":
		if v.Refreshing || (action == "register") != (v.Status == "draft") {
			return conflict
		}
		if action == "register" {
			if strings.TrimSpace(in.ClientID) == "" || len(in.ClientID) > 1024 || strings.IndexFunc(in.ClientID, unicode.IsControl) >= 0 {
				return invalid
			}
			v.ClientID = in.ClientID
			v.Status = "signin"
		}
		if strings.TrimSpace(in.ClientSecret) == "" || len(in.ClientSecret) > 8192 || strings.IndexFunc(in.ClientSecret, unicode.IsControl) >= 0 {
			return invalid
		}
		v.Generation = newID()
		secret, err := c.Box.Seal(v.secretKey(), secretbox.FormatJSON, in.ClientSecret)
		if err != nil {
			return err
		}
		v.secret = secret
	case "label":
		if !labelOK(in.Label) {
			return invalid
		}
		v.Label = strings.TrimSpace(in.Label)
	case "pause":
		if in.Paused == nil || v.Status != "connected" {
			return conflict
		}
		v.Paused = *in.Paused
	case "disconnect":
		if v.Epoch == "" {
			return conflict
		}
		v.Epoch, v.Account, v.Granted = "", "", ""
		v.token = nil
		v.Refreshing = false
		v.Rejected = false
		if v.Status != "blocked" {
			v.Status = "signin"
		}
	case "delete":
	default:
		return problem{404, "Unknown MCP action"}
	}
	empty := false
	err := c.Write(ctx, func(tx *sql.Tx) error {
		if action == "disconnect" || action == "delete" {
			if err := clearApprovals(tx, v); err != nil {
				return err
			}
		}
		if action != "delete" {
			return save(tx, v, true)
		}
		if err := changed(tx.Exec("DELETE FROM mcp_servers WHERE registration=? AND version=?", v.registration, v.version)); err != nil {
			return err
		}
		return tx.QueryRow("SELECT NOT EXISTS(SELECT 1 FROM mcp_servers)").Scan(&empty)
	})
	if err != nil {
		return err
	}
	if empty {
		c.present.Store(false)
	}
	if action == "rotate" || action == "delete" || action == "disconnect" {
		c.drop(v.registration)
	}
	if action == "pause" || action == "disconnect" || action == "delete" {
		c.forward.Cancel(v.id, "")
	}
	return nil
}
func clearApprovals(tx *sql.Tx, v server) error {
	_, err := tx.Exec("DELETE FROM mcp_approvals WHERE registration=?", v.registration)
	return err
}
func (c *Controller) access(ctx context.Context, action string, v server, in input) (any, error) {
	var token string
	if action == "approve" && !v.ready(c.Origin) {
		return nil, conflict
	}
	if (in.Caller == "") == (in.Name == "") || in.Name != "" && (!labelOK(in.Name) || action == "remove") {
		return nil, invalid
	}
	err := c.Write(ctx, func(tx *sql.Tx) error {
		if action == "remove" {
			if err := changed(tx.Exec("DELETE FROM mcp_approvals WHERE registration=? AND caller=?", v.registration, in.Caller)); err != nil {
				return err
			}
		} else {
			if in.Name != "" {
				var err error
				in.Caller, token, err = c.CreateCaller(ctx, tx, strings.TrimSpace(in.Name))
				if err != nil {
					return err
				}
			}
			if err := changed(tx.Exec(`INSERT INTO mcp_approvals(registration,caller,epoch,authority,approval)
 SELECT ?,id,?,?,? FROM callers WHERE id=? AND revoked=0 ON CONFLICT DO NOTHING`, v.registration, v.Epoch, v.authority(), newID(), in.Caller)); err != nil {
				return err
			}
		}
		return save(tx, v, true)
	})
	if err != nil {
		return nil, err
	}
	if action == "remove" {
		c.forward.Cancel(v.id, in.Caller)
	}
	if token != "" {
		return map[string]string{"token": token}, nil
	}
	return nil, nil
}
