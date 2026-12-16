// Package mcpbridge manages remote MCP authorization, credential custody and
// Streamable HTTP forwarding independently of the proxy's generic route editor.
package mcpbridge

import (
	"context"
	"time"
)

// Metadata pins the destinations reviewed before the operator supplied a secret.
type Metadata struct {
	Resource              string `json:"url"`
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	AuthMethod            string `json:"auth_method"`
	Scope                 string `json:"requested_scope"`
	RequireIssuer         bool   `json:"require_issuer"`
}
type Credentials struct{ ClientID, ClientSecret string }
type Token struct {
	AccessToken, RefreshToken, Scope string
	Expiry                           time.Time
}
type ProbeResult struct {
	Protocol     string   `json:"protocol"`
	Capabilities []string `json:"capabilities"`
	Tools        []string `json:"tools"`
	Partial      bool     `json:"partial"`
}

// Binding identifies exactly one downstream approval for one sign-in.
type Binding struct{ Server, Caller, Registration, Approval, Epoch string }
type Target struct {
	Binding               Binding
	Resource, AccessToken string
	Revision              int64
}
type Hooks struct {
	Acquire  func(context.Context) (Target, error)
	Valid    func(Binding) bool
	Rejected func(Target)
	Record   func(status int, bytes int64)
}
