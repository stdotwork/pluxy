package main

import (
	"strings"
	"testing"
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
