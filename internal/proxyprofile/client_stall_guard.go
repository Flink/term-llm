package proxyprofile

import "math"

const (
	MinStallGuardThreshold = 0.0
	MaxStallGuardThreshold = 1.0
	MinStallGuardNudges    = 1
	MaxStallGuardNudges    = 3
)

// ClientStallGuard holds proxy-distributed stall guard policy overrides for a
// provider or model entry. Model entries are decoded strictly, so new fields
// require a new discovery capability and a compatible AdvertisedFor projection.
type ClientStallGuard struct {
	Enabled   *bool    `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Shadow    *bool    `json:"shadow,omitempty" yaml:"shadow,omitempty"`
	Threshold *float64 `json:"threshold,omitempty" yaml:"threshold,omitempty"`
	MaxNudges *int     `json:"max_nudges,omitempty" yaml:"max_nudges,omitempty"`
}

// IsZero reports whether no stall guard override fields are set.
func (g *ClientStallGuard) IsZero() bool {
	return g == nil || (g.Enabled == nil && g.Shadow == nil && g.Threshold == nil && g.MaxNudges == nil)
}

func (g *ClientStallGuard) validate(prefix string) error {
	if g == nil {
		return nil
	}
	if g.Threshold != nil {
		v := *g.Threshold
		if math.IsNaN(v) || math.IsInf(v, 0) || v < MinStallGuardThreshold || v > MaxStallGuardThreshold {
			return fieldErr(prefix+".threshold", "%s.threshold must be between 0 and 1", prefix)
		}
	}
	if g.MaxNudges != nil {
		v := *g.MaxNudges
		if v < MinStallGuardNudges || v > MaxStallGuardNudges {
			return fieldErr(prefix+".max_nudges", "%s.max_nudges must be between %d and %d", prefix, MinStallGuardNudges, MaxStallGuardNudges)
		}
	}
	return nil
}
