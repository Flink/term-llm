package mcpbridge

import (
	"context"
	"database/sql"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/app/proxy/forwardhttp"
	"github.com/term-llm/term-llm/internal/app/proxy/providerplan"
	"github.com/term-llm/term-llm/internal/app/proxy/requesthistory"
)

func (c *Controller) binding(v server, caller string) (Binding, error) {
	b := Binding{Server: v.id, Registration: v.registration, Epoch: v.Epoch, Caller: caller}
	err := c.DB.QueryRow(`SELECT a.approval FROM mcp_approvals a JOIN callers u ON u.id=a.caller
 WHERE u.revoked=0 AND a.registration=? AND a.caller=? AND a.epoch=? AND a.authority=?`, v.registration, caller, v.Epoch, v.authority()).Scan(&b.Approval)
	return b, err
}
func (c *Controller) bound(v server, b Binding) bool {
	now, err := c.binding(v, b.Caller)
	return err == nil && now == b
}
func (c *Controller) valid(b Binding) bool {
	c.Mu.RLock()
	defer c.Mu.RUnlock()
	// A live fence needs only public metadata, not the credential blobs.
	var data, authority string
	err := c.DB.QueryRow(`SELECT s.data,a.authority FROM mcp_servers s
 JOIN mcp_approvals a ON s.registration=a.registration JOIN callers u ON u.id=a.caller
 WHERE s.id=? AND s.registration=? AND a.caller=? AND a.approval=? AND a.epoch=? AND u.revoked=0`, b.Server, b.Registration, b.Caller, b.Approval, b.Epoch).Scan(&data, &authority)
	if err != nil || c.ctx.Err() != nil {
		return false
	}
	v := server{id: b.Server, registration: b.Registration}
	return c.decode(&v, data) == nil && v.ready(c.Origin) && v.Epoch == b.Epoch && v.authority() == authority
}
func (c *Controller) admit(id, token, method string) (Binding, *requesthistory.Record, int) {
	c.Mu.RLock()
	defer c.Mu.RUnlock()
	if token == "" {
		return Binding{}, nil, 401
	}
	caller, name, err := c.Caller(token)
	if err == sql.ErrNoRows {
		return Binding{}, nil, 401
	}
	if err != nil || c.ctx.Err() != nil {
		return Binding{}, nil, 503
	}
	v, err := c.load(id)
	if err == sql.ErrNoRows || v.Status == "draft" {
		return Binding{}, nil, 404
	}
	if err != nil {
		return Binding{}, nil, 503
	}
	b, err := c.binding(v, caller)
	if err == sql.ErrNoRows {
		return Binding{}, nil, 403
	}
	if err != nil || !v.ready(c.Origin) {
		return Binding{}, nil, 503
	}
	if method != "DELETE" && method != "POST" && method != "GET" {
		method = "OTHER"
	}
	rec := &requesthistory.Record{ID: newID(), Started: time.Now().UnixMilli(), CallerID: caller, CallerName: name, Route: id, Provider: id, Revision: v.version, Method: method, Path: "/", LocalPrefix: v.mount(), Outcome: "unknown"}
	return b, rec, 0
}
func (c *Controller) dispatch(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/mcp/"), "/")
	if !providerplan.Slug.MatchString(id) || r.URL.RawQuery != "" || r.URL.ForceQuery || len(r.Header.Values("Upgrade")) != 0 || forwardhttp.HasConnectionToken(r.Header, "upgrade") {
		http.Error(w, "invalid MCP request target", 400)
		return
	}
	if origins := r.Header.Values("Origin"); len(origins) > 0 && (len(origins) != 1 || origins[0] != c.Origin) {
		http.Error(w, "invalid origin", 403)
		return
	}
	select {
	case c.capacity <- struct{}{}:
		defer func() { <-c.capacity }()
	default:
		http.Error(w, "MCP concurrency limit", 503)
		return
	}
	select {
	case c.Slots <- struct{}{}:
		defer func() { <-c.Slots }()
	default:
		http.Error(w, "proxy concurrency limit", 503)
		return
	}
	var token string
	if values := r.Header.Values("Authorization"); len(values) == 1 {
		scheme, credential, _ := strings.Cut(values[0], " ")
		token = credential
		if !strings.EqualFold(scheme, "Bearer") || strings.ContainsAny(token, " ,\t") {
			token = ""
		}
	}
	b, rec, status := c.admit(id, token, r.Method)
	if status != 0 {
		if status == 401 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Bridge"`)
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	if r.Method == http.MethodPost {
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" || len(r.Header.Values("Content-Encoding")) > 0 {
			http.Error(w, "MCP requires unencoded application/json", http.StatusUnsupportedMediaType)
			return
		}
	}
	// No global snapshot lock across the ledger write. The approval (including
	// its non-reusable ID) is checked again before any upstream work.
	if err := c.Start(r.Context(), rec); err != nil {
		http.Error(w, "request ledger unavailable", 503)
		return
	}
	c.forward.Serve(w, r, b, Hooks{
		Acquire: func(ctx context.Context) (Target, error) { return c.acquire(ctx, b, false) },
		Valid:   c.valid, Rejected: c.reject,
		Record: func(status int, bytes int64) {
			rec.Ended = time.Now().UnixMilli()
			rec.TotalMS = rec.Ended - rec.Started
			rec.Status, rec.Received = status, bytes
			rec.Outcome = "completed"
			if status < 200 || status >= 400 {
				rec.Outcome = "failed"
			}
			_ = c.Finish(*rec)
		},
	})
}
