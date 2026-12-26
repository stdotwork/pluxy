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
	for _, want := range []string{"http://192.168.1.20:7589 (local network): the connection was refused\n", "http://100.100.5.5:7589 (Tailscale), in use\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("link status lacks %q:\n%s", want, out)
		}
	}
	srv, _ = fakeConfigCore(t, map[string]string{"GET /link": linked + used + `]}`})
	if out, _, _ := runLogs(srv, false, "link", "status"); strings.Contains(out, "addresses of your home") {
		t.Errorf("link status lists the one address its first line names already:\n%s", out)
	}
}

func TestLinkToTheHomesNewAddressKeepsTheLink(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"POST /link": `{"state":"linked","name":"laptop","match":"one-two-three","home":{"core_id":"h","name":"server","address":"http://192.168.1.30:7589"}}`})
	out, errOut, code := runLogs(srv, false, "link", "192.168.1.30")
	if code != 0 || errOut != "" || !strings.Contains(out, "still linked to your home, server") {
		t.Fatalf("link on a device: %d %q %q, want it to say the link stays and ask for no approval", code, out, errOut)
	}
}

func TestLinkStatusSaysWhatToDoWhenTheHomeIsAway(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"GET /link": `{"state":"linked","name":"laptop","home":{"name":"server","address":"http://192.168.1.20:7589"},"connection":"offline","last_error":"refused"}`})
	if out, _, _ := runLogs(srv, false, "link", "status"); !strings.Contains(out, "pluxy link <address>") {
		t.Errorf("link status of a device offline does not say how to give the home's new address:\n%s", out)
	}
}

func TestLinkStatusSaysALinkIsUnderWayOrWhyItFailed(t *testing.T) {
	for reply, want := range map[string][]string{
		`{"started_at":"2026-12-24T14:02:08Z"}`:                                                                                      {"linking to the address you gave now, since "},
		`{"started_at":"2026-12-24T14:02:08Z","join_code":true}`:                                                                     {"linking with a join code now, since ", "cannot be cancelled until your home answers"},
		`{"started_at":"2026-12-24T14:02:08Z","address":"http://192.168.1.20:7589"}`:                                                 {"linking to http://192.168.1.20:7589 now, since "},
		`{"started_at":"2026-12-24T14:02:08Z","ended_at":"2026-12-24T14:02:23Z","error":"this join code was revoked: make another"}`: {"not linked to a home\n", "the last try to link failed at ", ": this join code was revoked: make another\n"},
	} {
		srv, _ := fakeConfigCore(t, map[string]string{"GET /link": `{"state":"none","core_id":"d","name":"laptop","attempt":` + reply + `}`})
		out, errOut, code := runLogs(srv, false, "link", "status")
		if code != 0 || errOut != "" {
			t.Fatalf("link status: %d %q %q", code, out, errOut)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("link status lacks %q:\n%s", w, out)
			}
		}
		if strings.Contains(out, "not linked") != strings.Contains(reply, "ended_at") {
			t.Errorf("link status of %s says:\n%s", reply, out)
		}
	}
}

func TestLinkStatusSaysWhereTheHomeMoved(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"GET /link": `{"state":"none","core_id":"d","name":"laptop","ended":{"why":"unlinked_by_home","at":"2026-12-24T14:02:08Z","home":{"name":"server"},"moved_to":"attic"}}`})
	if out, _, _ := runLogs(srv, false, "link", "status"); !strings.Contains(out, "your home moved from server to attic at ") || !strings.Contains(out, "run pluxy device add on attic") {
		t.Errorf("link status after the home moved does not say where, and what to do:\n%s", out)
	}
}
