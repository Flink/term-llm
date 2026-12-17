package proxyprofile

import "testing"

func TestBridgeTunnelAuthority(t *testing.T) {
	for _, value := range []string{"bridge.example", "bridge.example:443", "bridge.example:8443", "[2606:4700:4700::1111]:443"} {
		if !ValidPublicAuthority(value) {
			t.Errorf("did not preserve %q", value)
		}
	}
	for _, value := range []string{"", "localhost", "127.0.0.1", "10.1.2.3", "[::1]", "user@bridge.example", "https://bridge.example", "bridge.example/", "bridge.example?x", "bridge.example#x", "bridge.example:65536", "bridge.example:", "bridge.example\r\nX: injected"} {
		if ValidPublicAuthority(value) {
			t.Errorf("accepted unsafe authority %q", value)
		}
	}
}
