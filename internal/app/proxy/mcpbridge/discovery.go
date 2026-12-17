package mcpbridge

import (
	"net/url"

	"github.com/term-llm/term-llm/internal/proxyprofile"
)

// ClientServers runs under the proxy snapshot lock. Read only this caller's
// grants, without loading encrypted credentials or other callers' approvals.
func (c *Controller) ClientServers(caller string) ([]proxyprofile.MCPDiscoveryServer, error) {
	out := []proxyprofile.MCPDiscoveryServer{}
	if !c.Present() {
		return out, nil
	}
	origin, err := url.Parse(c.Origin)
	if err != nil {
		return nil, err
	}
	// Host is optional tunnel metadata, not a destination. Don't send an
	// unsupported override that would invalidate an otherwise usable catalogue.
	var host string
	if origin.Scheme == "https" && proxyprofile.ValidPublicAuthority(origin.Host) {
		host = origin.Host
	}
	rows, err := c.DB.Query(`SELECT s.id,s.registration,s.data,a.epoch,a.authority FROM mcp_servers s
 JOIN mcp_approvals a ON a.registration=s.registration JOIN callers u ON u.id=a.caller
 WHERE a.caller=? AND u.revoked=0 ORDER BY s.id`, caller)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v server
		var data, epoch, authority string
		if err := rows.Scan(&v.id, &v.registration, &data, &epoch, &authority); err != nil {
			return nil, err
		}
		if err := c.decode(&v, data); err != nil {
			return nil, err
		}
		if v.ready(c.Origin) && v.Epoch == epoch && v.authority() == authority {
			out = append(out, proxyprofile.MCPDiscoveryServer{ID: v.id, Host: host})
		}
	}
	return out, rows.Err()
}
