package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/term-llm/term-llm/internal/proxyprofile"
)

func TestMCPV2DiscoveryAdvertisesApprovedServersToCapableCallers(t *testing.T) {
	d := newDemoBridge(t, false)
	d.signIn()
	token := d.approve("worker")
	s := d.service.Load()

	type mcpEntry struct {
		ID   string `json:"id"`
		Host string `json:"host"`
	}
	fetch := func(capable bool) (map[string]json.RawMessage, []mcpEntry) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/_proxy/client/v2/providers", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if capable {
			req.Header.Set(proxyprofile.ClassificationDiscoveryHeader, proxyprofile.MCPDiscoveryCapability)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("discovery status = %d: %s", w.Code, w.Body.String())
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
			t.Fatal(err)
		}
		var out struct {
			Providers  []json.RawMessage `json:"providers"`
			MCPServers []mcpEntry        `json:"mcp_servers"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !capable {
			if _, present := raw["mcp_servers"]; present {
				t.Fatal("legacy discovery included mcp_servers")
			}
		}
		if len(out.Providers) != 0 {
			t.Fatalf("unexpected providers: %s", w.Body.String())
		}
		return raw, out.MCPServers
	}

	if _, servers := fetch(false); len(servers) != 0 {
		t.Fatal("legacy client received MCP servers")
	}
	raw, servers := fetch(true)
	if _, present := raw["mcp_servers"]; !present {
		t.Fatal("capable discovery omitted mcp_servers")
	}
	if len(servers) != 1 || servers[0].ID != "library" || servers[0].Host != "bridge.example.com" {
		t.Fatalf("unexpected MCP discovery: %+v", servers)
	}

	// Paused servers are not live access.
	d.action("pause", map[string]any{"paused": true}, nil)
	if _, servers := fetch(true); len(servers) != 0 {
		t.Fatalf("paused server advertised: %+v", servers)
	}
	d.action("pause", map[string]any{"paused": false}, nil)
	if _, servers := fetch(true); len(servers) != 1 {
		t.Fatal("resumed server missing from discovery")
	}

	// Removing approval revokes discovery without invalidating the caller.
	caller := d.state().Approved[0]
	d.action("remove", map[string]any{"caller": caller}, nil)
	if _, servers := fetch(true); len(servers) != 0 {
		t.Fatalf("unapproved server advertised: %+v", servers)
	}
}
