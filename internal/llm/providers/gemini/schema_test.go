package gemini

import (
	"reflect"
	"slices"
	"testing"
)

// A required list built from map order changes the tool declaration between
// identical requests, which defeats Gemini's implicit prefix caching.
func TestNormalizeSchemaForGeminiRequiredIsDeterministic(t *testing.T) {
	t.Parallel()

	keys := []string{"zeta", "alpha", "mike", "bravo", "yankee", "charlie", "xray", "delta"}
	props := map[string]interface{}{}
	for _, key := range keys {
		props[key] = map[string]interface{}{"type": "string"}
	}
	input := map[string]interface{}{"type": "object", "properties": props}
	want := slices.Sorted(slices.Values(keys))

	for range 20 {
		if got := normalizeSchemaForGemini(input)["required"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("required = %v, want sorted %v", got, want)
		}
	}
}
