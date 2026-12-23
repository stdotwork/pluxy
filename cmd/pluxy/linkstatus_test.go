package main

import (
	"strings"
	"testing"
)

func TestLinkStatusListsTheAddressesOfAHomeWithSeveral(t *testing.T) {
	const linked = `{"state":"linked","core_id":"d","name":"laptop","home":{"core_id":"h","name":"server","address":"http://100.100.5.5:7589"},"connection":"online","addresses":[`
	const used = `{"url":"http://100.100.5.5:7589","kind":"tailnet","in_use":true}`
	srv, _ := fakeConfigCore(t, map[string]string{"GET /link": linked + `{"url":"http://192.168.1.20:7589","kind":"home","given":true,"error":"the connection was refused"},` + used + `]}`})
	out, errOut, code := runLogs(srv, false, "link", "status")
	if code != 0 || errOut != "" {
		t.Fatalf("link status: %d %q %q", code, out, errOut)
	}
	for _, want := range []string{"http://192.168.1.20:7589 (home network): the connection was refused\n", "http://100.100.5.5:7589 (Tailscale), in use\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("link status lacks %q:\n%s", want, out)
		}
	}
	srv, _ = fakeConfigCore(t, map[string]string{"GET /link": linked + used + `]}`})
	if out, _, _ := runLogs(srv, false, "link", "status"); strings.Contains(out, "addresses of your home") {
		t.Errorf("link status lists the one address its first line names already:\n%s", out)
	}
}
