package e2e

import (
	"net/http"
	"testing"
	"time"
)

func TestAnAccountTheHomeTurnsOffUntilATimeComesBackOnItsDevice(t *testing.T) {
	t.Parallel()
	home, dev := startLendingHome(t), startLendingDevice(t)
	addTestKeyAccount(t, home.base, "work")
	linkDevice(t, home.linkCore, dev)
	lent := func() bool { return dev.sources(t)["work"] == "home" }
	within(t, 15*time.Second, "the device lists your home's account", lent)
	until := time.Now().Add(5 * time.Second)
	if code := manage(t, home.base, http.MethodPatch, "/accounts/work", map[string]any{"disabled": true, "disabled_until": until}, nil); code != http.StatusOK {
		t.Fatalf("turning work off until %s: status %d", until, code)
	}
	within(t, 4*time.Second, "the device drops the account", func() bool { return !lent() })
	within(t, 20*time.Second, "the device has the account again", lent)
	if time.Now().Before(until) {
		t.Errorf("the account came back %s early", time.Until(until))
	}
}
