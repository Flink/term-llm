package providerplan

import (
	"errors"
	"maps"
	"slices"
)

// Draft is either a full preset/relay creation, or one route being added or edited.
type Draft struct {
	ConfigYAML string  `json:"config_yaml,omitempty"`
	Create     *Create `json:"create,omitempty"`
	Route      *Route  `json:"route,omitempty"`
	Replace    string  `json:"replace,omitempty"`
	Secret     string  `json:"secret,omitempty"`
	Value      string  `json:"value,omitempty"`
}

// EditRoute applies an editor's route to private slices/maps. It cannot move a
// route into another provider, or accidentally test another route with the same name.
func (p *Plan) EditRoute(d Draft) error {
	if d.Route == nil || d.Create != nil {
		return errors.New("Supply exactly one draft route or provider")
	}
	r := *d.Route
	if d.Replace != "" {
		i := slices.IndexFunc(p.Routes, func(old Route) bool { return old.Name == d.Replace })
		if i < 0 || r.Name != d.Replace || p.Routes[i].Provider != r.Provider {
			return errors.New("Route changed; refresh before testing")
		}
		p.Routes = slices.Clone(p.Routes)
		p.Routes[i] = r
	} else {
		p.Routes = append(slices.Clone(p.Routes), r)
		if _, exists := p.Providers[r.Provider]; !exists {
			next := make(map[string]Provider, len(p.Providers)+1)
			maps.Copy(next, p.Providers)
			next[r.Provider] = Provider{Label: r.Provider}
			p.Providers = next
		}
	}
	if d.Value != "" && (!Slug.MatchString(d.Secret) || len(SecretReferences([]Route{r})[d.Secret]) == 0) {
		return errors.New("The test key must be referenced by the draft route")
	}
	return nil
}
