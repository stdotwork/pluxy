package main

import (
	"strings"
	"testing"
)

func TestStatusAndGlanceNameADeviceThatAsksToLink(t *testing.T) {
	const asks = `"link_requests":[{"id":"r1","name":"laptop","os":"darwin","limited_to":["work"],"replaces":"studio","match":"amber-otter-maple"}]`
	const line = "laptop (macOS) asks to link to this pluxy, match phrase amber-otter-maple: when the device shows the same, run pluxy device approve amber-otter-maple\n" +
		"  Approval unlinks studio. laptop gets only work.\n"
	srv, _ := fakeConfigCore(t, map[string]string{
		"GET /status": `{"version":"dev",` + asks + `}`,
		"GET /glance": `{"needs_you":0,"pools":[],` + asks + `}`,
	})
	for _, command := range []string{"status", "glance"} {
		out, _, code := runLogs(srv, false, command)
		if code != 0 || !strings.Contains(out, line) || strings.Contains(out, "Nothing needs you") {
			t.Errorf("pluxy %s: %d, lacks %q or says nothing needs you:\n%s", command, code, line, out)
		}
	}
}
