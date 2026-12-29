package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestDeviceListNamesTheSystemsTheWayAPersonDoes(t *testing.T) {
	reply := `{"devices":[` +
		`{"id":"a","name":"mac","os":"darwin","version":"dev","online":true},` +
		`{"id":"b","name":"box","os":"linux","version":"dev"},` +
		`{"id":"c","name":"pc","os":"windows","version":"dev"},` +
		`{"id":"d","name":"odd","os":"plan9","version":"dev"}],` +
		`"requests":[{"id":"r","match":"one-two-three","name":"newmac","os":"darwin","asked_at":"2026-12-16T10:00:00Z"}]}`
	srv, _ := fakeConfigCore(t, map[string]string{"GET /devices": reply})
	out, errOut, code := runLogs(srv, false, "device", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("device list: %d %q %q", code, out, errOut)
	}
	for _, want := range []string{"mac ", "macOS", "Linux", "Windows", "plan9"} {
		if !strings.Contains(out, want) {
			t.Errorf("device list lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "darwin") || strings.Contains(out, "linux") || strings.Contains(out, "windows") {
		t.Errorf("device list shows a raw system name:\n%s", out)
	}
	asked := out[strings.Index(out, "waiting for an answer"):]
	if !strings.Contains(asked, "macOS") {
		t.Errorf("the waiting requests do not name the system as macOS:\n%s", asked)
	}
}

func TestDeviceListJSONKeepsTheSystemsRawName(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"GET /devices": `{"devices":[{"id":"a","name":"mac","os":"darwin","online":true}]}`})
	out, errOut, code := runLogs(srv, false, "device", "list", "--json")
	if code != 0 || errOut != "" || !strings.Contains(out, `"os":"darwin"`) {
		t.Errorf("device list --json: %d %q %q", code, out, errOut)
	}
}

func TestDeviceListsDistinguishOldReportsFromCurrentProblems(t *testing.T) {
	reply := `{"devices":[
		{"id":"a","name":"Desk","online":true,"since":"2026-12-16T10:00:00Z",
		 "status":{"reported_at":"2026-12-16T10:00:00Z","routing_current":false,"accounts":[{"id":"private-account","state":"needs_login"},{"id":"two","state":"exhausted"},{"id":"three","state":"needs_login","disabled":true}],
		 "packages":[{"id":"test/alpha","state":"crashed"}],"tools":[{"id":"codex","name":"Codex","state":"needs-update"}]}},
		{"id":"b","name":"Lab","online":true,"since":"2026-12-16T10:01:00Z",
		 "status":{"reported_at":"2026-12-16T10:00:00Z","accounts":[{"id":"private-account","state":"banned"}],"packages":[]}},
		{"id":"c","name":"Away","online":false,"status":{"routing_current":true,"routing_state":"applied","reported_at":"2026-12-16T10:00:00Z","accounts":[],"packages":[]}},
		{"id":"d","name":"Empty","online":true,"since":"2026-12-16T10:00:00Z","limited_to":[],
		 "status":{"reported_at":"2026-12-16T10:01:00Z","accounts":[],"packages":[]}},
		{"id":"e","name":"Older","online":true},
		{"id":"f","name":"Partial","online":true,"since":"2026-12-16T10:00:00Z",
		 "status":{"reported_at":"2026-12-16T10:01:00Z","accounts":[],"more_accounts":2,"packages":[]}},
		{"id":"g","name":"OldCore","online":true,"status":{"reported_at":"2026-12-16T10:01:00Z","accounts":[],"packages":[]}},
		{"id":"h","name":"Skew","online":true,"since":"2026-12-16T10:01:00Z","status":{"current":true,"reported_at":"2026-12-16T10:00:00Z","accounts":[],"packages":[]}}
	]}`
	srv, _ := fakeConfigCore(t, map[string]string{"GET /devices": reply})
	out, errOut, code := runLogs(srv, false, "device", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("device list: %d %q %q", code, out, errOut)
	}
	var r management.DevicesReply
	if err := json.Unmarshal([]byte(reply), &r); err != nil {
		t.Fatal(err)
	}
	o := &overview{devices: r.Devices}
	for name, got := range map[string]string{"plain": out, "terminal": plainLines(o.deviceLines(r, 60)), "live": plainLines(o.deviceRows(60))} {
		for device, want := range map[string]string{"Desk": "3 issues", "Lab": "before reconnect", "Away": "before disconnect", "Empty": "no accounts", "Older": "no report", "Partial": "2 accounts", "OldCore": "timing unknown", "Skew": "no accounts"} {
			var row string
			for _, l := range strings.Split(got, "\n") {
				if strings.Contains(l, device) {
					row = l
					break
				}
			}
			if !strings.Contains(row, want) {
				t.Errorf("%s lacks %q for %s in %q", name, want, device, row)
			}
		}
		if !strings.Contains(strings.ToLower(got), "routing") || !strings.Contains(strings.Join(strings.Fields(got), " "), "3 issues pending") {
			t.Errorf("%s lacks pending routing alongside account, package and tool issues:\n%s", name, got)
		}
		if strings.Contains(got, "applied") {
			t.Errorf("%s shows a routing success from a disconnected computer:\n%s", name, got)
		}
		if strings.Contains(got, "private-") {
			t.Errorf("%s leaked account details", name)
		}
	}
	out, errOut, code = runLogs(srv, false, "device", "show", "Lab")
	if code != 0 || errOut != "" || !strings.Contains(out, "before reconnect") {
		t.Errorf("device show: %d %q %q", code, out, errOut)
	}
	for name, want := range map[string][]string{"Desk": {"Codex", "needs-update", "crashed"}, "Away": {"before disconnect"}, "Lab": {"before reconnect"}} {
		d, err := findDevice(r, name)
		if err != nil {
			t.Fatal(err)
		}
		got := plainLines(o.deviceDetail(d, 80))
		for _, word := range want {
			if !strings.Contains(got, word) {
				t.Errorf("device show %s lacks %q:\n%s", name, word, got)
			}
		}
	}
}

func TestDeviceListSeparatesAvailableAccountsFromSavedAccess(t *testing.T) {
	reply := `{"devices":[{"id":"a","name":"Desk","online":false,"limited_to":[],"last_seen":"2026-12-16T10:00:00Z",
		"status":{"reported_at":"2026-12-16T10:00:00Z","accounts":[{"id":"chatgpt","state":"ok","source":"home"}],"packages":[]}}],
		"accounts":[{"id":"chatgpt","lent":true}]}`
	srv, _ := fakeConfigCore(t, map[string]string{"GET /devices": reply})
	out, errOut, code := runLogs(srv, false, "device", "list")
	if code != 0 || errOut != "" || !strings.Contains(out, "home access saved here") || !strings.Contains(out, "Desk gets no accounts") || !strings.Contains(out, "CAN SHARE") || strings.Contains(out, "accounts lent to the devices") {
		t.Errorf("device list: %d %q %q", code, out, errOut)
	}
}

func TestDeviceRoutingUsesTheCurrentConnectionAndSettings(t *testing.T) {
	for _, tc := range []struct {
		name, fields, summary, detail string
		advice                        bool
	}{
		{"same second, previous link", `"current":false,"routing_state":"failed"`, "before reconnect", "before reconnect", false},
		{"previous link success", `"current":false,"routing_current":true,"routing_state":"applied"`, "before reconnect", "before reconnect", false},
		{"same second, current link", `"current":true,"routing_state":"failed"`, "failed", "failed to apply", true},
		{"rejection", `"current":true,"routing_state":"rejected"`, "rejected", "rejected", true},
		{"format", `"current":true,"routing_state":"incompatible"`, "mismatch", "unsupported format", true},
		{"older home", `"current":true,"routing_state":"applied"`, "unknown", "reported as applied. this may predate your changes", false},
		{"older progress", `"current":true,"routing_state":"applying"`, "unknown", "was applying home routing", false},
		{"unknown future state", `"current":true,"routing_state":"private-value"`, "1 account", "last report", false},
		{"no confirmation", `"current":true,"routing_current":false`, "pending", "confirm the latest home routing settings", false},
		{"previous success", `"current":true,"routing_current":false,"routing_state":"applied"`, "pending", "confirm the latest home routing settings", false},
		{"previous failure", `"current":true,"routing_current":false,"routing_state":"failed"`, "pending", "confirm the latest home routing settings", false},
		{"in progress", `"current":true,"routing_current":true,"routing_state":"applying"`, "applying", "applying the latest home routing settings", false},
		{"success", `"current":true,"routing_current":true,"routing_state":"applied"`, "applied", "applied the latest home routing settings", false},
		{"failure", `"current":true,"routing_current":true,"routing_state":"failed"`, "failed", "latest home routing settings failed to apply", true},
		{"latest rejected", `"current":true,"routing_current":true,"routing_state":"rejected"`, "rejected", "rejected the latest home routing settings", true},
		{"latest incompatible", `"current":true,"routing_current":true,"routing_state":"incompatible"`, "mismatch", "latest home routing settings use an unsupported format", true},
		{"unknown", `"current":true,"routing_current":true,"routing_state":"unknown"`, "unknown", "latest home routing settings is unknown", false},
		{"missing result", `"current":true,"routing_current":true`, "unknown", "latest home routing settings is unknown", false},
		{"future result", `"current":true,"routing_current":true,"routing_state":"private-value"`, "unknown", "latest home routing settings is unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := `{"devices":[{"id":"a","name":"Desk","online":true,"since":"2026-12-16T10:00:00Z",
				"status":{"reported_at":"2026-12-16T10:00:00Z",` + tc.fields + `,
				"accounts":[{"id":"work","source":"home","state":"ok"}],"packages":[]}}]}`
			srv, _ := fakeConfigCore(t, map[string]string{"GET /devices": reply})
			var r management.DevicesReply
			if err := json.Unmarshal([]byte(reply), &r); err != nil {
				t.Fatal(err)
			}
			o := &overview{devices: r.Devices}
			list, errOut, code := runLogs(srv, false, "device", "list")
			if code != 0 || errOut != "" {
				t.Fatalf("device list: %d %q", code, errOut)
			}
			for _, got := range []string{list, plainLines(o.deviceLines(r, 40)), plainLines(o.deviceLines(r, 60)), plainLines(o.deviceRows(40))} {
				if !strings.Contains(got, tc.summary) || strings.Contains(got, "private-value") ||
					strings.Contains(got, "applied") != (tc.summary == "applied") {
					t.Errorf("device list lacks %q or shows the wrong state:\n%s", tc.summary, got)
				}
			}
			show, errOut, code := runLogs(srv, false, "device", "show", "Desk")
			if code != 0 || errOut != "" {
				t.Fatalf("device show: %d %q", code, errOut)
			}
			for _, got := range []string{show, plainLines(o.deviceDetail(r.Devices[0], 60))} {
				text := strings.ToLower(strings.Join(strings.Fields(got), " "))
				if !strings.Contains(text, tc.detail) || strings.Contains(text, "private-value") ||
					strings.Contains(text, "applied") != strings.Contains(tc.detail, "applied") ||
					strings.Contains(text, "latest") != strings.Contains(tc.detail, "latest") ||
					strings.Contains(text, "pluxy link status") != tc.advice {
					t.Errorf("device show lacks %q or has incorrect routing advice:\n%s", tc.detail, got)
				}
			}
		})
	}
}
