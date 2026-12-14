package providerhealth

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// HeaderRuleSpec is the subset of a route's SetHeaders entry that affects upstream auth/routing.
type HeaderRuleSpec struct {
	Exchange            string
	ExchangeFingerprint string
	Secret              string
	Prefix              string
	Value               *string
	HasSecret           bool
}

// DestinationSpec describes one compiled upstream destination of a route.
type DestinationSpec struct {
	PathPrefix string
	Upstream   string
	TargetURL  string
	Allow      []string
	SetHeaders map[string]HeaderRuleSpec
	Headers    http.Header
}

// RouteFingerprintInput captures every route and credential setting whose change
// invalidates prior upstream health evidence. Cosmetic fields such as provider
// display labels are intentionally excluded.
type RouteFingerprintInput struct {
	Provider     string
	Profile      string
	Account      string
	Redirects    string
	WebSocket    bool
	Allow        []string
	ClientValues []string
	Destinations []DestinationSpec
}

// RouteFingerprint returns a canonical SHA-256 hex digest of route routing and
// static credential configuration. Compiled header values are hashed so raw
// secrets never leave memory or appear on disk.
func RouteFingerprint(in RouteFingerprintInput) string {
	h := sha256.New()
	writeField(h, "provider", in.Provider)
	writeField(h, "profile", in.Profile)
	writeField(h, "account", in.Account)
	writeField(h, "redirects", in.Redirects)
	writeField(h, "websocket", fmt.Sprint(in.WebSocket))
	writeSortedStrings(h, "allow", in.Allow)
	writeSortedStrings(h, "client_values", in.ClientValues)

	dests := slices.Clone(in.Destinations)
	slices.SortFunc(dests, func(a, b DestinationSpec) int {
		if c := strings.Compare(a.PathPrefix, b.PathPrefix); c != 0 {
			return c
		}
		if c := strings.Compare(a.Upstream, b.Upstream); c != 0 {
			return c
		}
		return strings.Compare(a.TargetURL, b.TargetURL)
	})
	writeField(h, "dest_count", fmt.Sprint(len(dests)))
	for _, d := range dests {
		writeField(h, "path_prefix", d.PathPrefix)
		writeField(h, "upstream", d.Upstream)
		writeField(h, "target", d.TargetURL)
		writeSortedStrings(h, "dest_allow", d.Allow)
		for _, k := range slices.Sorted(maps.Keys(d.SetHeaders)) {
			rule := d.SetHeaders[k]
			val, hasVal := "", false
			if rule.Value != nil {
				val, hasVal = *rule.Value, true
			}
			if rule.Exchange != "" || rule.ExchangeFingerprint != "" {
				writeField(h, "rule", fmt.Sprintf("%s|%s|%s|%t|%s|%t|%s|%s", strings.ToLower(k), rule.Secret, rule.Prefix, hasVal, val, rule.HasSecret, rule.Exchange, rule.ExchangeFingerprint))
			} else {
				writeField(h, "rule", fmt.Sprintf("%s|%s|%s|%t|%s|%t", strings.ToLower(k), rule.Secret, rule.Prefix, hasVal, val, rule.HasSecret))
			}
		}
		for _, k := range slices.Sorted(maps.Keys(d.Headers)) {
			vals := slices.Clone(d.Headers[k])
			writeField(h, "hdr", strings.ToLower(k))
			writeField(h, "hdr_n", fmt.Sprint(len(vals)))
			for _, v := range vals {
				writeField(h, "hdr_v", v)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// AccountIdentity hashes the stable credential identity of a proxy-owned account.
// Routine OAuth access-token rotation keeps IdentityVersion unchanged; sign-out,
// replacement, reconnect, region or endpoint changes produce a new digest.
func AccountIdentity(name, kind, authMode string, identityVersion int64, region, endpoint, sharedID, accountID string) string {
	h := sha256.New()
	writeField(h, "name", name)
	writeField(h, "kind", kind)
	writeField(h, "auth_mode", authMode)
	writeField(h, "identity_version", fmt.Sprint(identityVersion))
	writeField(h, "region", region)
	writeField(h, "endpoint", endpoint)
	writeField(h, "shared_id", sharedID)
	writeField(h, "account_id", accountID)
	return hex.EncodeToString(h.Sum(nil))
}

// IdentityKey combines a route fingerprint and optional account identity digest.
func IdentityKey(routeFP, accountIdentity string) string {
	if accountIdentity == "" {
		return routeFP
	}
	h := sha256.New()
	writeField(h, "route", routeFP)
	writeField(h, "account", accountIdentity)
	return hex.EncodeToString(h.Sum(nil))
}

// UnencryptedUpstream reports whether an upstream scheme/host pair uses
// cleartext HTTP to a non-loopback host.
func UnencryptedUpstream(scheme, host string) bool {
	if scheme != "http" {
		return false
	}
	ip, _ := netip.ParseAddr(host)
	return !strings.EqualFold(host, "localhost") && !ip.Unmap().IsLoopback()
}

func writeField(h hash.Hash, key, value string) {
	fmt.Fprintf(h, "%s:%d:%s\n", key, len(value), value)
}

func writeSortedStrings(h hash.Hash, key string, values []string) {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	writeField(h, key+"_n", fmt.Sprint(len(sorted)))
	for _, v := range sorted {
		writeField(h, key, v)
	}
}
