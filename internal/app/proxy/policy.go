package proxy

import (
	"net/http"

	"github.com/term-llm/term-llm/internal/app/proxy/pathpolicy"
	"github.com/term-llm/term-llm/internal/app/proxy/providerplan"
)

var validatePolicy = providerplan.ValidatePolicy

// Path checks live in pathpolicy; these names keep proxy call sites short.
var (
	safePath            = pathpolicy.Safe
	canonicalPolicyPath = pathpolicy.Canonical
	allowEntryMatches   = pathpolicy.EntryMatches
)

func policyAllows(r Route, method, p string) bool { return pathpolicy.Allows(r.Allow, method, p) }

// ResponseBodyTap is an optional response-only observer seam. It must preserve
// bytes/backpressure and leave resp.Body with the same Close ownership. For 101 it
// must also preserve io.ReadWriteCloser and support concurrent Close/Read/Write.
// Installed before serving requests.
type ResponseBodyTap func(Route, *http.Response, *Record)
