package proxyprofile

import (
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// DiscoveryCapabilities returns the features advertised by a v2 discovery client.
func DiscoveryCapabilities(h http.Header) map[string]bool {
	capabilities := make(map[string]bool)
	for _, value := range h.Values(ClassificationDiscoveryHeader) {
		for token := range strings.SplitSeq(value, ",") {
			capabilities[strings.TrimSpace(token)] = true
		}
	}
	return capabilities
}

// MCPDiscoveryCapability opts in to Bridge MCP metadata in v2 discovery.
const MCPDiscoveryCapability = "mcp"

// MCPDiscoveryServer describes an approved mount, never a dial destination.
type MCPDiscoveryServer struct {
	ID   string `json:"id"`
	Host string `json:"host,omitempty"`
}

// ValidPublicAuthority accepts a bare HTTP authority for a tunnel's Host
// field. Preserve even an explicit :443: Bridge compares the complete Host.
// This is not a dial safety check; clients must dial only their configured URL.
func ValidPublicAuthority(raw string) bool {
	host, ok := authorityHostname(raw)
	if !ok {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return false
		}
	} else if !strings.Contains(host, ".") || strings.HasSuffix(strings.TrimSuffix(host, "."), ".localhost") || strings.ContainsAny(host, "[]:") {
		return false
	}
	return true
}

// ValidHostAuthority validates a manual Host field, including local virtual
// hosts. It does not change the destination or authorize dialing that host.
func ValidHostAuthority(raw string) bool {
	_, ok := authorityHostname(raw)
	return ok
}

func authorityHostname(raw string) (string, bool) {
	if len(raw) > 255 || !httpguts.ValidHostHeader(raw) || strings.ContainsAny(raw, "%@,\\/?#") || strings.HasSuffix(raw, ":") {
		return "", false
	}
	u, err := url.Parse("https://" + raw)
	if err != nil || u.Host != raw || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", false
		}
	}
	return strings.ToLower(u.Hostname()), true
}
