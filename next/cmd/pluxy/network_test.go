package main

import (
	"strings"
	"testing"
)

func TestNetworkSharePrintsWhereTheHomeListsDevicesWhenCoreCannotSeeThroughTheShare(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"POST /network/tailscale/share": `{"id":"tailscale","label":"Tailscale","state":"running",
		"notes":[{"code":"devices_at_loopback","message":"On this computer pluxy cannot tell which device comes through the share, so the home lists every device that does at 127.0.0.1, not at its tailnet address."}],
		"addresses":[{"url":"https://home.tail.example","kind":"tailnet"}],"peers":[],
		"share":{"state":"on","url":"https://home.tail.example","target":"http://127.0.0.1:7589"}}`})
	out, errOut, code := runLogs(srv, false, "network", "share", "tailscale")
	if code != 0 || !strings.Contains(out, "core is shared through Tailscale at https://home.tail.example") {
		t.Fatalf("network share: %d %q %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "note: Tailscale: On this computer pluxy cannot tell which device comes through the share, so the home lists every device that does at 127.0.0.1") {
		t.Fatalf("network share does not say where the home lists devices:\n%s", errOut)
	}
}
