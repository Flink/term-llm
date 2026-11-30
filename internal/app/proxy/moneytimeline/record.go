package moneytimeline

import (
	"github.com/term-llm/term-llm/internal/app/proxy/pricing"
	"github.com/term-llm/term-llm/internal/app/proxy/usagetap"
	"time"
)

// MoneyRecord is a frozen finish-time snapshot mapped by the owner from request
// JSON. App is explicit attribution, never inferred from prompt or User-Agent.
type MoneyRecord struct {
	Started                         time.Time
	DeviceID, Device, App, Provider string
	Tag                             string `json:"tag,omitempty"`
	Paused                          bool
	Money                           pricing.Money
	Usage                           *usagetap.ObservedUsage `json:"usage,omitempty"`
}
