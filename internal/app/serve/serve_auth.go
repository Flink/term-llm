package serve

import (
	"strings"

	appserver "github.com/term-llm/term-llm/internal/app/serve/server"
)

func resolveServeAuthMode(authFlagSet bool, authMode string, allowNoAuthSet bool, allowNoAuth bool) (string, error) {
	return ResolveAuthMode(authFlagSet, authMode, allowNoAuthSet, allowNoAuth)
}

func isLoopbackHost(host string) bool { return appserver.IsLoopbackHost(host) }

// plainHTTPConnectionWarning explains the browser connection limit when
// browsers are likely to reach the web UI directly over plain HTTP. Browsers
// cap HTTP/1.1 at six connections per origin across every tab, and each
// visible tab keeps up to two streams open. Loopback binds are normally fronted
// by a local proxy, and an https public URL means a proxy terminates TLS.
func plainHTTPConnectionWarning(ui bool, host, publicURL string) string {
	if !ui || isLoopbackHost(host) || strings.HasPrefix(strings.ToLower(publicURL), "https://") {
		return ""
	}
	return "warning: browsers share 6 HTTP/1.1 connections per origin across all tabs; " +
		"serve the UI through an HTTPS (HTTP/2) proxy to use several visible windows at once"
}

func generateServeToken() (string, error) { return appserver.GenerateToken() }
