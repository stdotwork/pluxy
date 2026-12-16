package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func addKeyAccount(t *testing.T, base string, srv *oauthtest.Server, id string) {
	t.Helper()
	var l loginReply
	body := map[string]any{"id": id, "method": "api_key", "settings": map[string]string{"base_url": srv.URL},
		"input": map[string]string{"api_key": srv.IssueToken("text")}}
	if code := manage(t, base, "POST", "/accounts", body, &l); code != http.StatusAccepted {
		t.Fatalf("adding the key account: status %d", code)
	}
	for deadline := time.Now().Add(15 * time.Second); l.Login.State == "pending" && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("adding the key account: %+v", l.Login)
	}
}

func TestRemovingADeviceListsTheAPIKeysItWasLent(t *testing.T) {
	t.Parallel()
	for _, offline := range []bool{false, true} {
		name := "online"
		if offline {
			name = "offline"
		}
		t.Run(name, func(t *testing.T) {
			srv := oauthtest.New(t)
			home := oauthLinkCore(t)
			dev := startStoppableHome(t)
			addKeyAccount(t, home.base, srv, "work-key")
			deviceLogin(t, home.base, srv, "signed-in")

			linkDevice(t, home, dev.linkCore)
			within(t, 10*time.Second, "the device lists both lent accounts", func() bool {
				s := dev.sources(t)
				return s["work-key"] == "home" && s["signed-in"] == "home"
			})
			if offline {
				dev.stop()
				within(t, 10*time.Second, "the home sees the device go", func() bool { return !home.devices(t).Devices[0].Online })
			}

			device := home.devices(t).Devices[0]
			r := home.cli(t, "device", "remove", "--json", device.ID)
			var got mgmt.DeviceRemoved
			if r.code != 0 || json.Unmarshal([]byte(r.stdout), &got) != nil {
				t.Fatalf("pluxy device remove --json: %+v", r)
			}
			if len(got.Keys) != 1 || got.Keys[0].ID != "work-key" || got.Keys[0].Why == "" || got.Keys[0].Name == "" {
				t.Fatalf("keys = %+v, want only the API key account, not the sign-in whose token expires", got.Keys)
			}
		})
	}
}

func TestDeviceRemovePrintsTheKeysToRotate(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := oauthLinkCore(t)
	dev := oauthLinkCore(t)
	addKeyAccount(t, home.base, srv, "work-key")
	linkDevice(t, home, dev)
	within(t, 10*time.Second, "the device lists the key account", func() bool { return dev.sources(t)["work-key"] == "home" })

	r := home.cli(t, "device", "remove", home.devices(t).Devices[0].Name)
	if r.code != 0 || !strings.HasPrefix(r.stdout, "unlinked ") || !strings.Contains(r.stdout, "work-key") || !strings.Contains(r.stdout, "pluxy account set") {
		t.Fatalf("pluxy device remove: %+v", r)
	}
}

func sentPrint(t *testing.T, home linkCore, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home.state, "devices.json"))
	if err != nil {
		return ""
	}
	var f struct {
		Devices []struct {
			Keys []struct{ ID, Print string }
		}
	}
	if json.Unmarshal(b, &f) != nil || len(f.Devices) == 0 {
		return ""
	}
	for _, k := range f.Devices[0].Keys {
		if k.ID == id {
			return k.Print
		}
	}
	return ""
}

func replaceKey(t *testing.T, home linkCore, srv *oauthtest.Server, id string) {
	t.Helper()
	if r := runCLIStdin(t, home.env, srv.IssueToken("text")+"\n", "account", "set", id, "api_key=-"); r.code != 0 {
		t.Fatalf("pluxy account set %s api_key=-: %+v", id, r)
	}
}

func removeDevice(t *testing.T, home linkCore) mgmt.DeviceRemoved {
	t.Helper()
	r := home.cli(t, "device", "remove", "--json", home.devices(t).Devices[0].ID)
	var got mgmt.DeviceRemoved
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &got) != nil {
		t.Fatalf("pluxy device remove --json: %+v", r)
	}
	return got
}

func TestAKeyReplacedOnTheHomeIsListedOnceAsTheNewOne(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := oauthLinkCore(t)
	dev := oauthLinkCore(t)
	addKeyAccount(t, home.base, srv, "work-key")
	linkDevice(t, home, dev)
	var first string
	within(t, 10*time.Second, "the home records the key it sent", func() bool {
		first = sentPrint(t, home, "work-key")
		return first != ""
	})
	replaceKey(t, home, srv, "work-key")
	within(t, 10*time.Second, "the home records the new key it sent", func() bool {
		now := sentPrint(t, home, "work-key")
		return now != "" && now != first
	})
	got := removeDevice(t, home)
	if len(got.Keys) != 1 || got.Keys[0].ID != "work-key" || strings.Contains(got.Keys[0].Why, "removed") {
		t.Fatalf("keys = %+v, want the account once, still on the home", got.Keys)
	}
}

func TestAKeyReplacedWhileTheDeviceWasOfflineIsNotListed(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := oauthLinkCore(t)
	dev := startStoppableHome(t)
	addKeyAccount(t, home.base, srv, "work-key")
	linkDevice(t, home, dev.linkCore)
	within(t, 10*time.Second, "the home records the key it sent", func() bool { return sentPrint(t, home, "work-key") != "" })
	dev.stop()
	within(t, 10*time.Second, "the home sees the device go", func() bool { return !home.devices(t).Devices[0].Online })
	sent := sentPrint(t, home, "work-key")
	replaceKey(t, home, srv, "work-key")
	time.Sleep(2 * time.Second)
	if now := sentPrint(t, home, "work-key"); now != sent {
		t.Fatalf("the home recorded a key for an offline device: %q, was %q", now, sent)
	}
	if got := removeDevice(t, home); len(got.Keys) != 0 {
		t.Fatalf("keys = %+v, want none: the device holds the replaced key", got.Keys)
	}
}

func TestTheKeyOfAnAccountRemovedFromTheHomeIsStillListed(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := oauthLinkCore(t)
	dev := oauthLinkCore(t)
	addKeyAccount(t, home.base, srv, "work-key")
	linkDevice(t, home, dev)
	within(t, 10*time.Second, "the device lists the key account", func() bool { return dev.sources(t)["work-key"] == "home" })
	within(t, 10*time.Second, "the home records the key it sent", func() bool { return sentPrint(t, home, "work-key") != "" })
	if r := home.cli(t, "account", "remove", "work-key"); r.code != 0 {
		t.Fatalf("pluxy account remove: %+v", r)
	}
	within(t, 10*time.Second, "the device drops the account", func() bool { return dev.sources(t)["work-key"] == "" })
	got := removeDevice(t, home)
	if len(got.Keys) != 1 || got.Keys[0].ID != "work-key" || !strings.Contains(got.Keys[0].Why, "removed from the home") {
		t.Fatalf("keys = %+v, want the key, with why it says its account was removed from the home", got.Keys)
	}
}
