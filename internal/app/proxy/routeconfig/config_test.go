package routeconfig

import "testing"

func TestEnabledDefaultsUseEffectiveYAMLFields(t *testing.T) {
	for _, tc := range []struct {
		yaml string
		want []bool
	}{
		{`routes: [{name: one}, {name: two, enabled: false}]`, []bool{true, false}},
		{`routes: [{name: disabled, <<: {enabled: false}}]`, []bool{false}},
		{`<<: {routes: [{name: default}]}`, []bool{true}},
		{`routes: [&disabled {name: first, enabled: false}, {<<: *disabled, name: second}]`, []bool{false, false}},
	} {
		c, err := Decode([]byte(tc.yaml))
		if err != nil || len(c.Routes) != len(tc.want) {
			t.Fatalf("%s: %v %v", tc.yaml, c.Routes, err)
		}
		for i, r := range c.Routes {
			if r.Enabled != tc.want[i] {
				t.Errorf("%s: route %d enabled = %v, want %v", tc.yaml, i, r.Enabled, tc.want[i])
			}
		}
	}
}
