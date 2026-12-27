package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNetworkSharePrintsWhereTheHomeListsDevicesWhenCoreCannotSeeThroughTheShare(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"POST /network/tailscale/share": `{"id":"tailscale","label":"Tailscale","state":"running",
		"notes":[{"code":"devices_at_loopback","message":"pluxy cannot tell the devices that come through the share apart, so their wrong keys share one count; your home lists them at 127.0.0.1, as it does wherever Tailscale runs."}],
		"addresses":[{"url":"https://home.tail.example","kind":"tailnet"}],"peers":[],
		"share":{"state":"on","url":"https://home.tail.example","target":"http://127.0.0.1:7589"}}`})
	out, errOut, code := runLogs(srv, false, "network", "share", "tailscale")
	if code != 0 || !strings.Contains(out, "core is shared through Tailscale at https://home.tail.example") {
		t.Fatalf("network share: %d %q %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "note: Tailscale: pluxy cannot tell the devices that come through the share apart, so their wrong keys share one count") {
		t.Fatalf("network share does not say where the home lists devices:\n%s", errOut)
	}
}

func TestNetworkUnshareNamesTheDevicesThatWentOffline(t *testing.T) {
	var shared atomic.Bool
	shared.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, mgmt) {
		case "GET /devices":
			through := `{"id":"` + strings.Repeat("a", 32) + `","name":"studio","match":"m","linked_at":"2026-12-01T00:00:00Z","online":` + strconv.FormatBool(shared.Load()) + `}`
			lan := `{"id":"` + strings.Repeat("b", 32) + `","name":"desk","match":"m","linked_at":"2026-12-01T00:00:00Z","online":true}`
			w.Write([]byte(`{"linking":{"open":false},"devices":[` + through + `,` + lan + `],"requests":[],"accounts":[]}`))
		case "DELETE /network/tailscale/share":
			shared.Store(false)
			w.Write([]byte(`{"id":"tailscale","label":"Tailscale","state":"running","notes":[],"addresses":[],"peers":[],"share":{"state":"off"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	out, errOut, code := runLogs(srv, false, "network", "unshare", "tailscale")
	if code != 0 || !strings.Contains(out, "core is not shared through Tailscale") {
		t.Fatalf("network unshare: %d %q %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "warning: studio went offline when core stopped sharing") || strings.Contains(errOut, "desk") {
		t.Fatalf("network unshare names the wrong devices:\n%s", errOut)
	}
	shared.Store(true)
	_, errOut, code = runLogs(srv, false, "network", "unshare", "tailscale", "--json")
	if code != 0 || !strings.Contains(errOut, "studio went offline") {
		t.Fatalf("network unshare --json: %d %q", code, errOut)
	}
}

func TestNetworkUnshareSaysNothingMoreWhenNoDeviceWentOffline(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{
		"GET /devices":                    `{"linking":{"open":false},"devices":[],"requests":[],"accounts":[]}`,
		"DELETE /network/tailscale/share": `{"id":"tailscale","label":"Tailscale","state":"running","notes":[],"addresses":[],"peers":[],"share":{"state":"off"}}`,
	})
	_, errOut, code := runLogs(srv, false, "network", "unshare", "tailscale")
	if code != 0 || errOut != "" {
		t.Fatalf("network unshare: %d %q", code, errOut)
	}
}

func TestNetworkUnshareDistinguishesMissingDeviceStatusFromAnEmptyList(t *testing.T) {
	online := ok(`{"devices":[{"id":"a","name":"studio","online":true}]}`)
	failed := cannedReply{503, apiError("unavailable", "try again")}
	const off = `{"id":"tailscale","label":"Tailscale","state":"running","share":{"state":"off"}}`
	for _, tc := range []struct {
		name          string
		before, after cannedReply
		offline       bool
	}{
		{"failed after", online, failed, false},
		{"failed before", failed, online, false},
		{"invalid reply", online, ok("{"), false},
		{"missing list", online, ok("{}"), false},
		{"empty list", online, ok(`{"devices":[]}`), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := scriptedCore(t, map[string][]cannedReply{
				"GET /devices":                    {tc.before, tc.after},
				"DELETE /network/tailscale/share": {ok(off)},
			})
			out, errOut, code := runLogs(srv, false, "network", "unshare", "tailscale", "--json")
			if code != exitOK || strings.TrimSpace(out) != off || strings.Contains(errOut, "studio went offline") != tc.offline || strings.Contains(errOut, "pluxy device list") == tc.offline {
				t.Errorf("network unshare: %d %q %q", code, out, errOut)
			}
		})
	}
}
