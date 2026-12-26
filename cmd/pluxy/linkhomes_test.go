package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestLinkSaysHowManyMachinesItLookedAtOrDidNotHearFromWhenItFindsNoHome(t *testing.T) {
	for _, tc := range []struct {
		name, reply, says, never string
	}{
		{"every machine looked at", `{"homes":[],"online":3,"checked":3,"complete":true}`,
			"found no pluxy home on the 3 other machines online", "looked at"},
		{"time ran out first", `{"homes":[],"online":120,"checked":100,"complete":false}`,
			"found no pluxy home on the 100 machines pluxy looked at, of the 120 online, and stopped there: to reach another one, give its address", "on the 120 other machines online"},
		{"no machine answered in time", `{"homes":[],"online":3,"checked":3,"unanswered":3,"complete":false}`,
			"none of the 3 machines online answered in time, so pluxy cannot tell whether a home runs there: try again in a moment, or give your home's address", "found no pluxy home"},
		{"one of several did not answer in time", `{"homes":[],"online":3,"checked":3,"unanswered":1,"complete":false}`,
			"1 machine of the 3 online did not answer in time, so pluxy cannot tell whether a home runs there: try again in a moment", "found no pluxy home"},
		{"the one machine online did not answer in time", `{"homes":[],"online":1,"checked":1,"unanswered":1,"complete":false}`,
			"the one machine online did not answer in time", "looked at"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, code := runAgainstReply(t, http.StatusOK, tc.reply, "link")
			if code != exitOK || !strings.Contains(stderr, tc.says) || strings.Contains(stderr, tc.never) {
				t.Errorf("pluxy link exited %d:\n%s\nwant it to say %q, never %q", code, stderr, tc.says, tc.never)
			}
		})
	}
}

func TestLinkSaysWhyItTriedOnlyHTTPSWhenItFindsNoHome(t *testing.T) {
	const note = `{"code":"https_only","message":"pluxy tried only https at 2 machines, not plain http, because Tailscale here runs in userspace networking, so a home that serves plain http is not found","fix":"run Tailscale with its own network interface, or give your home's https:// address"}`
	for _, tc := range []struct {
		name, reply string
		says        []string
	}{
		{"every machine looked at", `{"homes":[],"online":2,"checked":2,"complete":true,"note":` + note + `}`,
			[]string{"found no pluxy home on the 2 other machines online", "pluxy tried only https at 2 machines", "to fix: run Tailscale with its own network interface, or give your home's https:// address"}},
		{"no machine answered in time", `{"homes":[],"online":2,"checked":2,"unanswered":2,"complete":false,"note":` + note + `}`,
			[]string{"none of the 2 machines online answered in time", "pluxy tried only https at 2 machines", "to fix: run Tailscale"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, code := runAgainstReply(t, http.StatusOK, tc.reply, "link")
			if code != exitOK {
				t.Fatalf("pluxy link exited %d:\n%s", code, stderr)
			}
			for _, s := range tc.says {
				if !strings.Contains(stderr, s) {
					t.Errorf("stderr lacks %q:\n%s", s, stderr)
				}
			}
		})
	}
}

func TestDeviceAddSaysWhyAnAddressNeedsHTTPSWhereTailscaleRunsInUserspaceNetworking(t *testing.T) {
	const note = `"note":{"code":"userspace_networking","message":"Tailscale here runs in userspace networking: it passes the tailnet's connections on only to 127.0.0.1, and core listens on 203.0.113.9:7589, so no tailnet address reaches core","fix":"make core listen on 127.0.0.1 or on every address: pluxy settings set listen=0.0.0.0:7589"}`
	_, stderr, code := runAgainstReply(t, http.StatusOK, `{"linking":{"open":true},"addresses":[],"reachable":false,"why":"needs_https",`+note+`}`, "device", "add")
	if code != exitOK {
		t.Fatalf("pluxy device add exited %d:\n%s", code, stderr)
	}
	for _, want := range []string{"warning: this pluxy's addresses are on no local network, so a device links to them over plain http only through a network that encrypts them. Tailscale here runs in userspace networking", "to fix: make core listen on 127.0.0.1 or on every address"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "or tailnet") {
		t.Errorf("stderr says the address is on no tailnet, though Tailscale runs here:\n%s", stderr)
	}
	_, stderr, _ = runAgainstReply(t, http.StatusOK, `{"linking":{"open":true},"addresses":[],"reachable":false,"why":"needs_https"}`, "device", "add")
	if !strings.Contains(stderr, "on no local network or tailnet") {
		t.Errorf("without a note stderr should keep saying the addresses are on no home network or tailnet:\n%s", stderr)
	}
}
