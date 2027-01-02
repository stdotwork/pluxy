package main

import (
	"strings"
	"testing"
	"time"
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

func TestLinkStatusSeparatesHomeContactFromLocalUsageAndRouting(t *testing.T) {
	const linked = `{"state":"linked","name":"laptop","home":{"name":"server","address":"http://127.0.0.1:7589"},`
	for _, tc := range []struct {
		name, connection, fields, usage, routing string
	}{
		{"offline", "offline", `,"usage_pending":2,"routing_sync":{"state":"applied","last_applied_at":"2026-12-24T14:02:08Z"}`, "2 records awaiting home confirmation", "applied here"},
		{"confirmed after restart", "online", `,"routing_sync":{"state":"applied"}`, "pending count unknown", "confirmed here"},
		{"new failure", "online", `,"usage_pending":1,"routing_sync":{"state":"failed","last_applied_at":"2026-12-24T14:02:08Z"}`, "1 record awaiting home confirmation", "failed to apply here"},
		{"empty", "online", `,"usage_pending":0,"routing_sync":{"state":"applying"}`, "0 records awaiting home confirmation", "applying here"},
		{"unreadable", "online", `,"routing_sync":{"state":"rejected"}`, "pending count unknown", "rejected here"},
		{"format", "online", `,"routing_sync":{"state":"incompatible"}`, "pending count unknown", "unsupported format"},
		{"no application yet", "connecting", `,"usage_pending":20000,"routing_sync":{"state":"unknown"}`, "20000 records awaiting home confirmation", "unknown"},
		{"future", "online", `,"routing_sync":{"state":"private-value"}`, "pending count unknown", "unknown"},
		{"older core", "online", "", "pending count unknown", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := linked + `"connection":"` + tc.connection + `"` + tc.fields + "}"
			srv, _ := fakeConfigCore(t, map[string]string{"GET /link": reply})
			for _, terminal := range []bool{false, true} {
				sep := ": "
				if terminal {
					onTerminal(t, 60)
					sep = " "
				}
				out, errOut, code := runLogs(srv, terminal, "link", "status")
				if code != 0 || errOut != "" || strings.Contains(out, "private-value") {
					t.Fatalf("terminal=%t: %d %q %q", terminal, code, out, errOut)
				}
				said := strings.Join(strings.Fields(strings.ToLower(out)), " ")
				mustContain(t, "link status", said, tc.connection, "usage here"+sep+tc.usage, "home routing"+sep+tc.routing)
				if strings.Contains(said, "last applied here") != strings.Contains(tc.fields, "last_applied_at") {
					t.Errorf("wrong application history: %s", out)
				}
				if strings.Contains(tc.fields, "last_applied_at") && !terminal {
					at := time.Date(2026, 12, 24, 14, 2, 8, 0, time.UTC).Local()
					mustContain(t, "link status", out, "last applied here: "+at.Format(time.DateTime))
				}
			}
			if out, errOut, code := runLogs(srv, false, "link", "status", "--json"); code != 0 || errOut != "" || out != reply+"\n" {
				t.Errorf("link status --json changed the response: %d %q %q", code, out, errOut)
			}
		})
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
	onTerminal(t, 60)
	out, errOut, code := runLogs(srv, true, "link", "status")
	if code != 0 || errOut != "" || strings.Contains(out, "removed") {
		t.Fatalf("link status on a terminal: %d %q %q", code, out, errOut)
	}
	mustContain(t, "link status on a terminal", out, "moved from server to attic", "pluxy device add", "on attic", "pluxy link")
}

func TestLinkStatusAfterHomeUnlinksWithoutADestination(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"GET /link": `{"state":"none","core_id":"d","name":"laptop","ended":{"why":"unlinked_by_home","at":"2026-12-24T14:02:08Z","home":{"name":"server"},"message":"unlinked by home"}}`})
	for _, terminal := range []bool{false, true} {
		if terminal {
			onTerminal(t, 60)
		}
		out, errOut, code := runLogs(srv, terminal, "link", "status")
		if code != 0 || errOut != "" || strings.Contains(out, "home moved") {
			t.Fatalf("terminal=%t: %d %q %q", terminal, code, out, errOut)
		}
		said := strings.Join(strings.Fields(strings.ToLower(out)), " ")
		mustContain(t, "link status", said, "server", "local accounts", "history", "keys from that home", "tools", "pluxy account list", "pluxy device add on the home", "pluxy link -")
	}
}

func TestLocalUpdatesDoNotMeanAComputerIsBehind(t *testing.T) {
	const linked = `{"state":"linked","name":"laptop","home":{"core_id":"h","name":"server","address":"http://127.0.0.1:7589","version":"1.4.0"},"connection":"online","update":{"state":"local","allowed":false}}`
	const instruction = "update pluxy on that computer the way it was installed"
	srv, _ := fakeConfigCore(t, map[string]string{
		"GET /link":         linked,
		"PUT /link/updates": linked,
		"GET /devices":      `{"devices":[{"id":"dev1","name":"laptop","online":true,"version":"1.4.0","update":{"state":"local","latest":"1.4.0"}},{"id":"dev2","name":"desk","online":true,"version":"1.3.0","update":{"state":"local","latest":"1.4.0"}}]}`,
	})
	for _, c := range []struct {
		args   []string
		want   string
		advise bool
	}{
		{[]string{"link", "status"}, "connection: online", false},
		{[]string{"link", "updates", "allow"}, instruction, true},
		{[]string{"device", "show", "laptop"}, "pluxy 1.4.0", false},
		{[]string{"device", "show", "desk"}, "pluxy 1.3.0", true},
	} {
		out, errOut, code := runLogs(srv, false, c.args...)
		if code != 0 || !strings.Contains(out, c.want) || strings.Contains(out, instruction) != c.advise {
			t.Errorf("%v: exit %d, %s%s", c.args, code, out, errOut)
		}
	}
}
