package link

import "testing"

func TestMoveSafeAllowsOnlyEncryptedOrThisComputerOrATailnet(t *testing.T) {
	for address, want := range map[string]bool{
		"https://home.example.net:7589":   true,
		"https://192.168.1.20:7589":       true,
		"http://127.0.0.1:7589":           true,
		"http://[::1]:7589":               true,
		"http://100.101.102.103:7589":     true,
		"http://[fd7a:115c:a1e0::1]:7589": true,
		"http://192.168.1.20:7589":        false,
		"http://10.0.0.5:7589":            false,
		"http://home.example.net:7589":    false,
		"http://8.8.8.8:7589":             false,
		"not a url":                       false,
	} {
		if got := MoveSafe(address); got != want {
			t.Errorf("MoveSafe(%q) = %v, want %v", address, got, want)
		}
	}
}
