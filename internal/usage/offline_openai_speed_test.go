package usage

import (
	"strings"
	"testing"
	"time"
)

func TestOfflineOpenAISpeedPricing(t *testing.T) {
	cutoff := time.Date(2027, time.March, 1, 8, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		model, tier, label string
		at                 time.Time
		short, long        OfflineTokenPrices
		threshold          int64
	}{
		{"gpt-6.2-sol", "fast", "Fast", cutoff, OfflineTokenPrices{4_000_000, 20_000_000, 200_000, 5_000_000}, OfflineTokenPrices{8_000_000, 30_000_000, 400_000, 10_000_000}, 272_000},
		{"gpt-6.2-astra", "ultrafast", "promotion", cutoff.Add(-time.Nanosecond), OfflineTokenPrices{24_000_000, 120_000_000, 1_200_000, 30_000_000}, OfflineTokenPrices{48_000_000, 180_000_000, 2_400_000, 60_000_000}, 272_000},
		{"gpt-6.2-astra", "ultrafast", "list", cutoff, OfflineTokenPrices{48_000_000, 240_000_000, 2_400_000, 60_000_000}, OfflineTokenPrices{96_000_000, 360_000_000, 4_800_000, 120_000_000}, 272_000},
		{"gpt-6-astra", "ultrafast", "Ultrafast", cutoff.Add(-time.Hour), OfflineTokenPrices{60_000_000, 300_000_000, 6_000_000, 75_000_000}, OfflineTokenPrices{120_000_000, 450_000_000, 12_000_000, 150_000_000}, 272_000},
		{"gpt-6.1-sol", "ultrafast", "Ultrafast", cutoff.Add(-time.Hour), OfflineTokenPrices{12_000_000, 60_000_000, 600_000, 15_000_000}, OfflineTokenPrices{24_000_000, 90_000_000, 1_200_000, 30_000_000}, 272_000},
		{"gpt-5.5", "priority", "Fast", cutoff, OfflineTokenPrices{12_500_000, 75_000_000, 1_250_000, 0}, OfflineTokenPrices{}, 272_000},
		{"gpt-5.3-codex", "priority", "Fast", cutoff, OfflineTokenPrices{3_500_000, 28_000_000, 350_000, 0}, OfflineTokenPrices{}, 0},
	} {
		t.Run(tc.model+"/"+tc.label, func(t *testing.T) {
			p, ok := LookupOfflineOpenAISpeedPricing(tc.model, tc.tier, tc.at)
			if !ok || p.Currency != "USD" || p.AsOf != "2026-12-01" || !strings.Contains(p.Source, tc.label) || p.Base != tc.short || p.LongContextThreshold != tc.threshold {
				t.Fatalf("incorrect dated tariff: %+v", p)
			}
			if tc.long == (OfflineTokenPrices{}) {
				if p.LongContext != nil || p.CacheWriteTTL != "" {
					t.Fatalf("unsupported variant was priced: %+v", p)
				}
			} else if p.LongContext == nil || *p.LongContext != tc.long || p.CacheWriteTTL != "30m" {
				t.Fatalf("incorrect context/cache write tariff: %+v", p)
			}
		})
	}
	for _, tc := range []struct{ model, tier string }{
		{"gpt-6.2-sol-2026-12-01", "priority"},
		{"gpt-6-sol", "ultrafast"},
		{"gpt-6.2-sol", "flex"},
	} {
		if _, ok := LookupOfflineOpenAISpeedPricing(tc.model, tc.tier, cutoff); ok {
			t.Fatal("unpublished rate", tc)
		}
	}
	if _, ok := LookupOfflineOpenAISpeedPricing("gpt-6.2-sol", "ultrafast", time.Time{}); ok {
		t.Fatal("guessed promotion without a request time")
	}
}
