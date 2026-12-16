package proxy

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/term-llm/term-llm/internal/app/proxy/mcpbridge"
)

func (s *Service) openMCP() error {
	controller, err := mcpbridge.Open(mcpbridge.Host{
		Mu: &s.mu, DB: s.store.readDB, Lease: s.store.lease, Box: s.store.secretBox,
		Origin: s.opts.PublicURL, FileMode: s.opts.ConfigFile != "", Config: func() Config { return s.snap.config },
		Write: s.store.accountWrite, Slots: s.slots, Start: s.store.start, Finish: s.store.finish,
		ReadJSON: readJSONLimit, Reply: jsonReply,
		CreateCaller: func(ctx context.Context, tx *sql.Tx, name string) (string, string, error) {
			caller, token, err := insertCallerTx(ctx, tx, name, nil, s.snap, "", "", nil)
			return caller.ID, token, err
		},
		Caller: func(token string) (string, string, error) {
			caller, err := s.store.callerForToken(token)
			return caller.ID, caller.Name, err
		},
	}, s.opts.MaxBody, s.opts.RequestTimeout)
	s.mcp = controller
	return err
}
func (s *Service) mcpAPI(w http.ResponseWriter, r *http.Request, sess session, action string) {
	owner := deviceSetupOwner{principal: sess.principal, bearer: sess.bearer}
	id := "bearer"
	if !sess.bearer && s.passkey != nil {
		id = "passkey:" + sess.principal.SessionID
	} else if !sess.bearer {
		owner.tokenHash = hashToken(cookieValue(r, "tlp_admin"))
		id = "session:" + owner.tokenHash
	}
	s.mcp.Admin(w, r, action, mcpbridge.Owner{ID: id, Lock: func() (func(), bool) { return s.lockDeviceSetupOwner(owner) }})
}
