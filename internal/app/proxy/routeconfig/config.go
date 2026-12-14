// Package routeconfig decodes proxy configuration and plans non-destructive YAML imports.
package routeconfig

import (
	"bytes"
	"fmt"
	"io"

	"github.com/term-llm/term-llm/internal/app/proxy/exchange"
	"github.com/term-llm/term-llm/internal/app/proxy/pricing"
	"github.com/term-llm/term-llm/internal/app/proxy/providerplan"
	"github.com/term-llm/term-llm/internal/app/proxy/secretbox"
	"gopkg.in/yaml.v3"
)

const MaxSize = 1 << 20

type Config struct {
	Exchanges           map[string]exchange.Config       `json:"exchanges,omitempty" yaml:"exchanges,omitempty"`
	Accounts            map[string]AccountRef            `json:"accounts,omitempty" yaml:"accounts,omitempty"`
	Money               MoneySettings                    `json:"money,omitempty" yaml:"money,omitempty"`
	Routes              []providerplan.Route             `json:"routes" yaml:"routes"`
	Providers           map[string]providerplan.Provider `json:"providers" yaml:"providers"`
	Defaults            map[string]string                `json:"defaults,omitempty" yaml:"defaults,omitempty"`
	Secrets             map[string]secretbox.Ref         `json:"secrets" yaml:"secrets,omitempty"`
	StripRequestHeaders []string                         `json:"strip_request_headers,omitzero" yaml:"strip_request_headers"`
}

// AccountRef is operator-file-only, read once for a previously unknown name.
// Remove the source login after importing rotating credentials: this is a move,
// not a safe way to share a single-use refresh token between two installations.
type AccountRef struct {
	Kind string `json:"kind" yaml:"kind"`
	File string `json:"file" yaml:"file"`
}

// MoneySettings is optional. Budgets are warnings, never admission limits.
// The owner must persist these and validate under existing authenticated/CSRF
// routing. No exchange conversion or subscription fee is inferred.
type MoneySettings struct {
	Timezone string              `json:"timezone" yaml:"timezone"`
	Budget   *MoneyBudget        `json:"budget,omitempty" yaml:"budget,omitempty"`
	Rates    []pricing.MoneyRate `json:"rates,omitempty" yaml:"rates,omitempty"`
}
type MoneyBudget struct {
	Currency    string `json:"currency" yaml:"currency"`
	LimitMicros int64  `json:"limit_micros" yaml:"limit_micros"`
}

// ExportYAML omits host-only account bootstrap paths from portable configuration.
func (c Config) ExportYAML() ([]byte, error) {
	c.Accounts = nil
	return yaml.Marshal(c)
}

func Decode(data []byte) (Config, error) {
	var c Config
	if len(data) > MaxSize {
		return c, fmt.Errorf("configuration exceeds 1 MiB")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("invalid YAML configuration (check fields and types)")
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return c, fmt.Errorf("configuration must contain one document")
	}
	// Inspect the YAML nodes too: decoding into []string alone silently drops
	// null entries and coerces numbers and booleans to strings.
	var root yaml.Node
	var fields map[string]yaml.Node
	if yaml.Unmarshal(data, &root) != nil || len(root.Content) == 0 || root.Decode(&fields) != nil {
		return c, fmt.Errorf("invalid YAML configuration (check fields and types)")
	}
	if field, ok := fields["strip_request_headers"]; ok {
		var entries []yaml.Node
		if err := field.Decode(&entries); err != nil || entries == nil {
			return c, fmt.Errorf("strip_request_headers must be a list")
		}
		for i, entry := range entries {
			if entry.ShortTag() != "!!str" {
				return c, fmt.Errorf("strip_request_headers entry %d: expected a string", i+1)
			}
		}
	}
	// Resolve aliases and YAML merge keys before deciding that enabled was
	// omitted. Looking only at literal keys can reactivate a disabled route.
	if field, ok := fields["routes"]; ok {
		var entries []map[string]yaml.Node
		if field.Decode(&entries) != nil || len(entries) != len(c.Routes) {
			return c, fmt.Errorf("routes must contain only route definitions")
		}
		for i, entry := range entries {
			if _, present := entry["enabled"]; !present {
				c.Routes[i].Enabled = true
			}
		}
	}
	return c, nil
}
