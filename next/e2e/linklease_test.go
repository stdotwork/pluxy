package e2e

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

func oauthLinkCore(t *testing.T) linkCore {
	t.Helper()
	base, path, _ := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	return linkCore{base: base, state: filepath.Join(filepath.Dir(path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
}

func (c linkCore) sources(t *testing.T) map[string]string {
	t.Helper()
	var list accountList
	if code := manage(t, c.base, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK {
		t.Fatalf("GET /accounts: %d", code)
	}
	sources := map[string]string{}
	for _, a := range list.Accounts {
		sources[a.ID] = a.Source
	}
	return sources
}

func TestADeviceUsesItsHomesSignIn(t *testing.T) {
	srv := oauthtest.New(t)
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	refreshed := srv.RefreshCalls()

	linkDevice(t, home, dev)
	within(t, 10*time.Second, "the device lists the home's account", func() bool {
		return dev.sources(t)["work"] == "home"
	})
	within(t, 5*time.Second, "the home reports the account as lent", func() bool {
		accounts := home.devices(t).Accounts
		return len(accounts) == 1 && accounts[0].ID == "work" && accounts[0].Lent
	})

	if status := plainChat(t, home); status != http.StatusOK {
		t.Fatalf("a chat request to the home: status %d", status)
	}
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat request to the device: status %d", status)
	}
	tokens := srv.ChatTokens()
	if len(tokens) != 2 || tokens[0] == "" || tokens[0] != tokens[1] {
		t.Errorf("the upstream saw tokens %q, want the device to send the one the home used", tokens)
	}
	if n := srv.RefreshCalls(); n != refreshed {
		t.Errorf("refresh calls = %d, want %d: the device must not refresh a lent sign-in", n, refreshed)
	}

	name := home.devices(t).Devices[0].Name
	if r := home.cli(t, "devices", "remove", name); r.code != 0 {
		t.Fatalf("pluxy devices remove: %+v", r)
	}
	within(t, 10*time.Second, "the device drops the home's account", func() bool {
		_, listed := dev.sources(t)["work"]
		return !listed
	})
	if status := plainChat(t, dev); status == http.StatusOK {
		t.Error("the device still answers a chat request after it was removed from its home")
	}
}

func plainChat(t *testing.T, c linkCore) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp := post(t, ctx, c.base, clientKey, plainBody)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}
