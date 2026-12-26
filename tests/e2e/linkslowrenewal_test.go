package e2e

import (
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
)

func (c linkCore) labels(t *testing.T) map[string]string {
	t.Helper()
	var list struct {
		Accounts []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"accounts"`
	}
	if code := manage(t, c.base, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK {
		t.Fatalf("GET /accounts: %d", code)
	}
	labels := map[string]string{}
	for _, a := range list.Accounts {
		labels[a.ID] = a.Label
	}
	return labels
}

func TestADeviceGetsAChangeWhileItsHomeWaitsForASlowRenewal(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	linkDevice(t, home, dev)
	within(t, 10*time.Second, "the device lists your home's account", func() bool { return dev.sources(t)["work"] == "home" })
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat request to the device: status %d", status)
	}
	srv.UserID, srv.Email = "user-2", "other@example.test"
	deviceLogin(t, home.base, srv, "other")
	srv.UserID, srv.Email = "", ""
	within(t, 10*time.Second, "the device lists your home's second account", func() bool { return dev.sources(t)["other"] == "home" })

	release := srv.BlockRefresh()
	t.Cleanup(release)
	refreshed := srv.RefreshCalls()
	srv.RevokeAccess(lastChatToken(t, srv))
	answered := make(chan int, 1)
	go func() { answered <- plainChat(t, dev) }()
	within(t, 10*time.Second, "your home starts to renew the refused sign-in", func() bool { return srv.RefreshCalls() == refreshed+1 })

	if code := manage(t, home.base, http.MethodPatch, "/accounts/other", map[string]any{"label": "renamed"}, nil); code != http.StatusOK {
		t.Fatalf("renaming the second account on the home: status %d", code)
	}
	within(t, 5*time.Second, "the device shows the new name while your home still waits for the renewal", func() bool {
		return dev.labels(t)["other"] == "renamed"
	})
	release()
	<-answered
	within(t, 10*time.Second, "the device serves with the renewed sign-in", func() bool { return accountHealth(t, dev.base, "work").State == "ok" })
	if n := srv.RefreshCalls() - refreshed; n != 1 {
		t.Errorf("refresh calls = %d, want 1", n)
	}
}
