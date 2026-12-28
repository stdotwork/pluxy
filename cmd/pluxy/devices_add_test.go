package main

import (
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

const addReplyBase = `"open":true,"until":"2026-12-15T10:10:00Z"`

func runDeviceAdd(t *testing.T, reply string, args ...string) (string, string, int) {
	out, errOut, code, _ := runDeviceAddAt(t, reply, args...)
	return out, errOut, code
}

func runDeviceAddAt(t *testing.T, reply string, args ...string) (string, string, int, string) {
	t.Helper()
	srv, _ := fakeConfigCore(t, map[string]string{"POST /devices/linking": reply})
	out, errOut, code := runLogs(srv, false, append([]string{"device", "add"}, args...)...)
	return out, errOut, code, strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port)
}

func TestDeviceAddPrintsTheAddressesADeviceCanUse(t *testing.T) {
	out, errOut, code := runDeviceAdd(t, `{`+addReplyBase+`,"addresses":[{"url":"http://100.100.7.7:7589","kind":"tailnet"},{"url":"http://10.77.0.1:7589","kind":"home"}],"reachable":true}`)
	if code != 0 || errOut != "" {
		t.Fatalf("device add: %d %q %q", code, out, errOut)
	}
	first := strings.Index(out, "on the device, run: pluxy link http://100.100.7.7:7589 (tailnet)")
	second := strings.Index(out, "pluxy link http://10.77.0.1:7589 (local network)")
	if first < 0 || second < first {
		t.Errorf("device add lists the tailnet address first and the home network one after it:\n%s", out)
	}
	if strings.Contains(out, "<this computer's address>") {
		t.Errorf("device add still prints a placeholder address:\n%s", out)
	}
}

func TestDeviceAddWarnsWhenNoOtherComputerCanReachIt(t *testing.T) {
	out, errOut, code, port := runDeviceAddAt(t, `{`+addReplyBase+`,"addresses":[],"reachable":false,"why":"loopback"}`)
	if code != 0 {
		t.Fatalf("device add exits %d, want 0: %q %q", code, out, errOut)
	}
	for _, want := range []string{"warning: this pluxy listens only on this computer", "pluxy settings set listen=0.0.0.0:" + port, "pluxy network share tailscale"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("the warning lacks %q:\n%s", want, errOut)
		}
	}
	if strings.Contains(out, "on the device, run") {
		t.Errorf("device add gives a link command no device could use:\n%s", out)
	}
}

func TestDeviceAddJSONCarriesTheAddresses(t *testing.T) {
	out, errOut, code := runDeviceAdd(t, `{`+addReplyBase+`,"addresses":[{"url":"http://100.100.7.7:7589","kind":"tailnet"}],"reachable":true}`, "--json")
	if code != 0 || errOut != "" || !strings.Contains(out, `"addresses":[{"url":"http://100.100.7.7:7589","kind":"tailnet"}]`) || !strings.Contains(out, `"reachable":true`) {
		t.Errorf("device add --json: %d %q %q", code, out, errOut)
	}
}

func TestDeviceAddFallbackOnOlderHomes(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"POST /devices/linking": `{` + addReplyBase + `}`})
	client := &management.Client{URL: srv.URL}
	for core, want := range map[string]string{
		"http://[fd12::42]:7589":       "http://[fd12::42]:7589",
		"https://[fd12::42]":           "https://[fd12::42]",
		"http://[fe80::1%25eth0]:7589": "http://[fe80::1%25eth0]:7589",
		"http://[::1]:7589":            "http://<this computer's address>:7589",
		"https://[::]":                 "https://<this computer's address>",
		"http://0.0.0.0:7589":          "http://<this computer's address>:7589",
		"http://localhost":             "http://<this computer's address>",
		"http://192.168.1.20:7589":     "http://192.168.1.20:7589",
		"https://home.example":         "https://home.example",
	} {
		var out strings.Builder
		x := &invocation{ctx: t.Context(), client: client, target: target{url: core}, opts: opts{computers: 1}, stdout: &out}
		if err := runDevicesAdd(x); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "pluxy link "+want+"\n") {
			t.Errorf("device add at %s, want %q:\n%s", core, want, &out)
		}
	}
}

func TestHomeMoveGuidesReconnectionWithoutAssumingCodeCapacity(t *testing.T) {
	const reply = `{"home":{"name":"attic"},"moved":true,"sign_ins_travel":true,"sign_ins":["work"],"unlinked":["desk","laptop"]}`
	srv, _ := fakeConfigCore(t, map[string]string{"POST /home/move": reply})
	out, errOut, code := runLogs(srv, false, "home", "move", "example-code")
	if code != 0 || errOut != "" || strings.Contains(out, "same join code") || strings.Contains(out, "example-code") {
		t.Fatalf("home move: %d %q %q", code, out, errOut)
	}
	mustContain(t, "home move", out, "attic", "desk, laptop", "pluxy device add", "pluxy link", "tool keys")
}
