package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/management"
)

func TestTheHomeShowsTheAccountsAndPackagesItsDeviceReports(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	dev := oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "own")
	linkDevice(t, home, dev)

	within(t, 30*time.Second, "your home shows the device's own account and the one it lends", func() bool {
		d := home.devices(t).Devices
		if len(d) != 1 || d[0].Status == nil {
			return false
		}
		own := slices.IndexFunc(d[0].Status.Accounts, func(a mgmt.DeviceAccount) bool { return a.ID == "own" && a.Source == "login" && a.State == "ok" })
		lent := slices.IndexFunc(d[0].Status.Accounts, func(a mgmt.DeviceAccount) bool {
			return a.ID == "work" && a.Source == "home" && a.State == "ok" && a.QuotaOnly != nil && !*a.QuotaOnly
		})
		return own >= 0 && lent >= 0
	})
	name := home.devices(t).Devices[0].Name
	r := home.cli(t, "device", "show", name)
	if r.code != 0 || !strings.Contains(r.stdout, "own") || !strings.Contains(r.stdout, "your home") {
		t.Errorf("pluxy device show: %+v, want the device's own account and the lent one", r)
	}
	if r := home.cli(t, "account", "set", "work", "quota_only=true"); r.code != 0 {
		t.Fatalf("switch the lent account to quota only: %s", r)
	}
	within(t, 15*time.Second, "the device reports the change to quota only", func() bool {
		r := home.cli(t, "device", "show", name)
		return r.code == 0 && strings.Contains(r.stdout, "ok (quota only)")
	})
}
