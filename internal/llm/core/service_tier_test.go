package core

import (
	"reflect"
	"testing"
)

func TestModelSpeedTiers(t *testing.T) {
	model := ModelInfo{
		ServiceTiers: []ModelServiceTier{
			{ID: "custom", Name: "Custom"},
			{ID: " UltraFAST ", Description: "Lowest latency"},
			{ID: "priority", Name: "Fast Lane", Description: "2x speed"},
		},
		AdditionalSpeedTiers: []string{"fast", "ultrafast", "other", ""},
	}
	want := []ModelServiceTier{
		{ID: "priority", Name: "Fast Lane", Description: "2x speed"},
		{ID: "ultrafast", Name: "Ultrafast", Description: "Lowest latency"},
		{ID: "custom", Name: "Custom"},
		{ID: "other", Name: "other"},
	}
	if got := ModelSpeedTiers(model); !reflect.DeepEqual(got, want) {
		t.Fatalf("ModelSpeedTiers = %+v, want %+v", got, want)
	}
}

func TestResolveModelServiceTier(t *testing.T) {
	for _, tc := range []struct {
		available       []string
		requested, want string
	}{
		{[]string{"fast", "ultrafast"}, " ULTRAFAST ", "ultrafast"},
		{[]string{"fast"}, "ultrafast", "priority"},
		{nil, "ultrafast", ""},
		{[]string{"ultrafast"}, "fast", ""},
		{[]string{"fast"}, "FAST", "priority"},
		{[]string{"priority"}, "", ""},
		{nil, " futureTier ", "futureTier"},
	} {
		model := ModelInfo{AdditionalSpeedTiers: tc.available}
		if got := ResolveModelServiceTier(model, tc.requested); got != tc.want {
			t.Errorf("tier %q with %v resolved to %q, want %q", tc.requested, tc.available, got, tc.want)
		}
	}
}
