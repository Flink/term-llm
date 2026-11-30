package schema

import (
	"reflect"
	"slices"
	"testing"
)

// Map iteration order is random, so a required list built from it changes the
// serialized tool schema between identical requests. That breaks WebSocket
// continuation (which compares non-input fields) and prompt-cache prefixes.
func TestNormalizeSchemaForOpenAIRequiredIsDeterministic(t *testing.T) {
	t.Parallel()

	keys := []string{"zeta", "alpha", "mike", "bravo", "yankee", "charlie", "xray", "delta", "whiskey", "echo"}
	props := func() map[string]interface{} {
		out := map[string]interface{}{}
		for _, key := range keys {
			out[key] = map[string]interface{}{"type": "string"}
		}
		return out
	}
	top := props()
	top["echo"] = map[string]interface{}{"type": "object", "properties": props()}
	input := map[string]interface{}{"type": "object", "properties": top}
	want := slices.Sorted(slices.Values(keys))

	for range 20 {
		got := NormalizeSchemaForOpenAI(input)
		if required := got["required"]; !reflect.DeepEqual(required, want) {
			t.Fatalf("required = %v, want sorted %v", required, want)
		}
		echo := got["properties"].(map[string]interface{})["echo"].(map[string]interface{})
		if required := echo["required"]; !reflect.DeepEqual(required, want) {
			t.Fatalf("nested required = %v, want sorted %v", required, want)
		}
	}
}
