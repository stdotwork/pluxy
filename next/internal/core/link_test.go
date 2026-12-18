package core

import "testing"

func TestAMacIsNamedWithoutTheDotLocalItsNetworkNameCarries(t *testing.T) {
	for _, tc := range []struct{ goos, hostname, want string }{
		{"darwin", "Ana-MacBook-Pro.local", "Ana-MacBook-Pro"},
		{"darwin", "Ana-MacBook-Pro", "Ana-MacBook-Pro"},
		{"darwin", "studio.example.com", "studio.example.com"},
		{"darwin", "local", "local"},
		{"darwin", ".local", "pluxy"},
		{"darwin", "", "pluxy"},
		{"linux", "build.local", "build.local"},
		{"linux", "build", "build"},
		{"linux", " ", "pluxy"},
		{"windows", "DESKTOP-1", "DESKTOP-1"},
	} {
		if got := machineName(tc.goos, tc.hostname); got != tc.want {
			t.Errorf("machineName(%q, %q) = %q; want %q", tc.goos, tc.hostname, got, tc.want)
		}
	}
}
