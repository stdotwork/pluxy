package core

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func TestDevicesReplyNamesTheAddressesADeviceCanUse(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	home.SetListenAddr("127.0.0.1:7589")
	reply := devicesOf(t, home)
	if reply.Reachable || len(reply.Addresses) != 0 || reply.Why != management.WhyLoopback {
		t.Errorf("a core that listens on loopback replies %+v, want no addresses and why loopback", reply.HomeAddresses)
	}
	rec := manageCall(t, home.Management(), http.MethodPost, "/devices/linking", `{}`)
	if rec.Code != http.StatusOK || !jsonHas(rec.Body.Bytes(), `"why":"loopback"`) || !jsonHas(rec.Body.Bytes(), `"addresses":[]`) {
		t.Errorf("POST /devices/linking = %d %s, want the same addresses and why", rec.Code, rec.Body)
	}
}

func jsonHas(b []byte, s string) bool { return strings.Contains(string(b), s) }

func TestDevicesReplyFollowsTheAddressCoreIsBoundTo(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	home.SetListenAddr("0.0.0.0:7589")
	if reply := devicesOf(t, home); reply.Why == management.WhyLoopback {
		t.Errorf("a core bound to 0.0.0.0 replies %+v, want its computer's addresses, never loopback", reply.HomeAddresses)
	}
}
