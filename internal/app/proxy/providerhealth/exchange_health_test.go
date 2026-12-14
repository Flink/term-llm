package providerhealth

import (
	"net/http"
	"testing"
	"time"
)

func TestExchangeFingerprintAndStatusPrecedence(t *testing.T) {
	base := RouteFingerprintInput{
		Provider:  "relay-api",
		Redirects: "refuse",
		Allow:     []string{"GET /items/*"},
		Destinations: []DestinationSpec{{
			Upstream:   "https://api.example.test",
			TargetURL:  "https://api.example.test",
			SetHeaders: map[string]HeaderRuleSpec{"Authorization": {Exchange: "idp", ExchangeFingerprint: "fp-a", Prefix: "Bearer ", HasSecret: true}},
			Headers:    http.Header{"Authorization": {""}},
		}},
	}
	fp1 := RouteFingerprint(base)

	changedFP := base
	changedFP.Destinations = []DestinationSpec{{
		Upstream:   "https://api.example.test",
		TargetURL:  "https://api.example.test",
		SetHeaders: map[string]HeaderRuleSpec{"Authorization": {Exchange: "idp", ExchangeFingerprint: "fp-b", Prefix: "Bearer ", HasSecret: true}},
		Headers:    http.Header{"Authorization": {""}},
	}}
	if RouteFingerprint(changedFP) == fp1 {
		t.Fatal("exchange fingerprint change did not change route fingerprint")
	}

	changedName := base
	changedName.Destinations = []DestinationSpec{{
		Upstream:   "https://api.example.test",
		TargetURL:  "https://api.example.test",
		SetHeaders: map[string]HeaderRuleSpec{"Authorization": {Exchange: "idp-other", ExchangeFingerprint: "fp-a", Prefix: "Bearer ", HasSecret: true}},
		Headers:    http.Header{"Authorization": {""}},
	}}
	if RouteFingerprint(changedName) == fp1 {
		t.Fatal("exchange rename did not change route fingerprint")
	}

	tr := New()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	tr.SetClock(func() time.Time { return now })
	tr.RecordDispatch("relay-route", fp1, fp1, 0, DispatchObservation{Status: 200, Outcome: "complete"})

	// Disabled takes precedence over exchange error.
	disabled := Evaluate(tr, []RouteSpec{{Name: "relay-route", Enabled: false, ExchangeError: "token endpoint: HTTP 400 (invalid_grant)", RouteFingerprint: fp1, IdentityKey: fp1}}, nil)
	if disabled.Status != "grey" || disabled.Reason != "Disabled" {
		t.Fatalf("disabled exchange route: %+v", disabled)
	}

	// Active exchange error overrides prior fresh green success.
	failed := Evaluate(tr, []RouteSpec{{Name: "relay-route", Enabled: true, ExchangeError: "token endpoint: HTTP 400 (invalid_grant)", RouteFingerprint: fp1, IdentityKey: fp1}}, nil)
	if failed.Status != "red" || failed.Reason != "Credential exchange failed: token endpoint: HTTP 400 (invalid_grant)" {
		t.Fatalf("failed exchange route: %+v", failed)
	}

	// Clearing the exchange error restores green.
	recovered := Evaluate(tr, []RouteSpec{{Name: "relay-route", Enabled: true, RouteFingerprint: fp1, IdentityKey: fp1}}, nil)
	if recovered.Status != "green" || recovered.Reason != "" {
		t.Fatalf("recovered exchange route: %+v", recovered)
	}
}
