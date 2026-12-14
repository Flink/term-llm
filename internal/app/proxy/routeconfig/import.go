package routeconfig

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/term-llm/term-llm/internal/app/proxy/providerplan"
)

type Import struct {
	Revision     int64  `json:"revision"`
	YAML         string `json:"yaml"`
	Mode         string `json:"mode"`
	Preview      bool   `json:"preview"`
	Token        string `json:"token"`
	Confirmation string `json:"confirmation"`
}

type Changes struct {
	Destinations []string `json:"destinations"`
	Added        []string `json:"added"`
	Changed      []string `json:"changed"`
	Removed      []string `json:"removed"`
	GrantsLost   []string `json:"grants_lost"`
	Token        string   `json:"token"`
}

// Candidate builds a detached candidate. Check the *compiled* diff before
// allowing a merge: an omitted default in YAML can match its normalized value.
func (in Import) Candidate(active, incoming Config) (Config, error) {
	if incoming.StripRequestHeaders == nil {
		incoming.StripRequestHeaders = active.StripRequestHeaders
	}
	switch in.Mode {
	case "replace":
		if incoming.Routes == nil {
			return Config{}, fmt.Errorf("replacement requires an explicit routes list; use routes: [] to remove all routes")
		}
		return incoming, nil
	case "", "merge":
	default:
		return Config{}, fmt.Errorf("import mode must be merge or replace")
	}
	incoming.Providers = overlay(active.Providers, incoming.Providers)
	incoming.Secrets = overlay(active.Secrets, incoming.Secrets)
	incoming.Exchanges = overlay(active.Exchanges, incoming.Exchanges)
	incoming.Defaults = overlay(active.Defaults, incoming.Defaults)
	if emptyMoney(incoming.Money) {
		incoming.Money = active.Money
	}
	routes := slices.Clone(active.Routes)
	indexes := make(map[string]int, len(routes))
	for i, r := range routes {
		indexes[r.Name] = i
	}
	seen := make(map[string]bool)
	for _, r := range incoming.Routes {
		if seen[r.Name] {
			return Config{}, fmt.Errorf("route names must be unique immutable slugs")
		}
		seen[r.Name] = true
		if i, ok := indexes[r.Name]; ok {
			routes[i] = r
		} else {
			routes = append(routes, r)
		}
	}
	incoming.Routes = routes
	return incoming, nil
}

func overlay[T any](base, incoming map[string]T) map[string]T {
	if len(base) == 0 {
		return incoming
	}
	out := maps.Clone(base)
	maps.Copy(out, incoming)
	return out
}

func emptyMoney(m MoneySettings) bool {
	return m.Timezone == "" && m.Budget == nil && len(m.Rates) == 0
}

// Review binds the approval to this server, revision, mode, exact input and
// impact. No uploaded YAML or pending imports need to be stored on the server.
func (in Import) Review(key string, active, next Config, lost []string, resolved map[string]string) (Changes, error) {
	d := Changes{Added: []string{}, Changed: []string{}, Removed: []string{}, GrantsLost: lost}
	compare(&d, "Provider: ", active.Providers, next.Providers)
	before, after := named(active.Routes), named(next.Routes)
	compare(&d, "Route: ", before, after)
	compare(&d, "Exchange: ", active.Exchanges, next.Exchanges)
	compare(&d, "Secret reference: ", active.Secrets, next.Secrets)
	compare(&d, "Default: ", active.Defaults, next.Defaults)
	// Even the first global policy affects existing traffic. Allow a merge
	// to initialize global settings only on a proxy with no routes yet.
	if !reflect.DeepEqual(active.Money, next.Money) {
		d.setting("Money settings", emptyMoney(active.Money), emptyMoney(next.Money), len(active.Routes) > 0)
	}
	if !slices.Equal(active.StripRequestHeaders, next.StripRequestHeaders) {
		d.setting("Request header rules", len(active.StripRequestHeaders) == 0, len(next.StripRequestHeaders) == 0, len(active.Routes) > 0)
	}
	slices.Sort(d.Added)
	slices.Sort(d.Changed)
	slices.Sort(d.Removed)
	slices.Sort(d.GrantsLost)
	if in.Mode != "replace" && len(d.Changed)+len(d.Removed)+len(lost) > 0 {
		conflicts := slices.Concat(d.Changed, d.Removed)
		for _, name := range lost {
			conflicts = append(conflicts, "Approvals: "+name)
		}
		return Changes{}, fmt.Errorf("merge conflict: %s. Remove or rename conflicting entries; nothing was imported", strings.Join(conflicts, ", "))
	}
	// Limit the normalized export, not just each incoming snippet. Otherwise
	// repeated merges can produce a backup too large for the import endpoint.
	if err := checkExportSize(next, "Resulting configuration"); err != nil {
		return Changes{}, err
	}
	if in.Mode == "replace" {
		if err := checkExportSize(active, "Pre-replacement backup"); err != nil {
			return Changes{}, err
		}
	}
	d.Destinations = destinationChanges(before, after, lost, resolved)
	mac := hmac.New(sha256.New, []byte(key))
	// Money is also editable independently of the configuration mirror.
	if err := json.NewEncoder(mac).Encode([]any{in.Revision, in.Mode, in.YAML, active.Money, resolved, d}); err != nil {
		return Changes{}, fmt.Errorf("could not prepare import preview")
	}
	d.Token = hex.EncodeToString(mac.Sum(nil))
	if !in.Preview {
		if !hmac.Equal([]byte(in.Token), []byte(d.Token)) {
			return Changes{}, fmt.Errorf("preview this configuration before importing")
		}
		if in.Mode == "replace" && in.Confirmation != "REPLACE" {
			return Changes{}, fmt.Errorf("type REPLACE to confirm replacement")
		}
	}
	return d, nil
}

func checkExportSize(c Config, label string) error {
	data, err := c.ExportYAML()
	if err != nil {
		return fmt.Errorf("%s cannot be exported", label)
	}
	if len(data) > MaxSize {
		return fmt.Errorf("%s exceeds the 1 MiB YAML import limit; reduce the configuration before importing", label)
	}
	return nil
}

func (d Changes) Empty() bool {
	return len(d.Added)+len(d.Changed)+len(d.Removed)+len(d.GrantsLost) == 0
}

func (d *Changes) setting(label string, wasEmpty, nowEmpty, hasRoutes bool) {
	switch {
	case wasEmpty && nowEmpty:
		return
	case wasEmpty && !hasRoutes:
		d.Added = append(d.Added, label)
	case nowEmpty:
		d.Removed = append(d.Removed, label)
	default:
		d.Changed = append(d.Changed, label)
	}
}

func named(routes []providerplan.Route) map[string]providerplan.Route {
	out := make(map[string]providerplan.Route, len(routes))
	for _, r := range routes {
		// An exported route with no headers round-trips as {} instead of nil.
		if len(r.SetHeaders) == 0 {
			r.SetHeaders = nil
		}
		r.Rules = slices.Clone(r.Rules)
		for i, rule := range r.Rules {
			if len(rule.SetHeaders) == 0 {
				r.Rules[i].SetHeaders = nil
			}
		}
		out[r.Name] = r
	}
	return out
}

func compare[T any](d *Changes, label string, active, next map[string]T) {
	for name, old := range active {
		if value, ok := next[name]; !ok {
			d.Removed = append(d.Removed, label+name)
		} else if !reflect.DeepEqual(old, value) {
			d.Changed = append(d.Changed, label+name)
		}
	}
	for name := range next {
		if _, ok := active[name]; !ok {
			d.Added = append(d.Added, label+name)
		}
	}
}
