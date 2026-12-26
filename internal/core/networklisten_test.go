package core

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func localListenShown(t *testing.T, c *Core) string {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/network", "")
	var s management.NetworkStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
		t.Fatalf("GET /network = %d %s", rec.Code, rec.Body)
	}
	for _, m := range s.Methods {
		var d management.LocalDetail
		if m.ID == management.NetworkLocal && json.Unmarshal(m.Detail, &d) == nil {
			return d.Listen
		}
	}
	t.Fatalf("no local method in %s", rec.Body)
	return ""
}

func TestNetworkShowsTheListenAddressAsItWasAskedFor(t *testing.T) {
	for _, tc := range []struct{ name, wanted, bound, want string }{
		{"before binding", "", "", "127.0.0.1:0"},
		{"every IPv4 address", "0.0.0.0:7589", "[::]:7589", "0.0.0.0:7589"},
		{"every IPv6 address", "[::]:7589", "[::]:7589", "[::]:7589"},
		{"a port picked by the system", "0.0.0.0:0", "[::]:41000", "0.0.0.0:41000"},
		{"one address", "127.0.0.1:7589", "127.0.0.1:7589", "127.0.0.1:7589"},
		{"a socket another program handed over", "", "[::]:7589", "[::]:7589"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestHome(t)
			c := startLinkCore(t)
			c.SetListenAddr(tc.bound)
			c.SetListenWanted(tc.wanted)
			if got := localListenShown(t, c); got != tc.want {
				t.Errorf("GET /network says core listens on %q, want %q", got, tc.want)
			}
			if s := c.Status(); s.Listen != tc.want || s.ListenAfterRestart != "" {
				t.Errorf("status: listen %q, after restart %q; want %q and nothing waiting", s.Listen, s.ListenAfterRestart, tc.want)
			}
			if got := c.ListenAddr(); got != tc.bound {
				t.Errorf("ListenAddr() = %q, want the bound address %q", got, tc.bound)
			}
		})
	}
}
