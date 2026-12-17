package mcpbridge

import (
	"log"
	"time"
)

// endedTTL matches the review cookie lifetime: after that the browser can no
// longer present the cookie that identifies the ended attempt.
const endedTTL = 15 * time.Minute

// ended remembers why Bridge discarded a browser's sign-in, so the tab that
// started it can say why instead of silently reverting to "Sign in". It is
// keyed by the hash of the browser's review cookie and holds no secrets.
type ended struct {
	id, reason string
	at         time.Time
}

// discard drops an attempt the operator did not end themselves, logs the
// reason and keeps it for the owning browser. Caller holds Mu.
func (c *Controller) discard(reg, reason string) {
	a := c.attempts[reg]
	if a == nil {
		return
	}
	c.drop(reg)
	log.Printf("proxy mcp: %s sign-in discarded: %s", a.id, reason)
	now := time.Now()
	for key, e := range c.ended {
		if now.Sub(e.at) >= endedTTL {
			delete(c.ended, key)
		}
	}
	if len(c.ended) >= 64 {
		return
	}
	if c.ended == nil {
		c.ended = map[[32]byte]ended{}
	}
	c.ended[a.browser] = ended{id: a.id, reason: reason, at: now}
}

// endedFor returns why this browser's last sign-in was discarded, if it was.
// Caller holds Mu.
func (c *Controller) endedFor(browser [32]byte) (ended, bool) {
	e, ok := c.ended[browser]
	if !ok || browser == ([32]byte{}) || time.Since(e.at) >= endedTTL {
		return ended{}, false
	}
	return e, true
}
