package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

func (c linkCore) fromHome(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	for _, kept := range []string{c.credentials, filepath.Join(c.state, "home-settings.json"), filepath.Join(c.state, "home-keys.json")} {
		err := filepath.WalkDir(kept, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			raw, err := os.ReadFile(path)
			all.WriteString(path + "\n" + string(raw) + "\n")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return all.String()
}

func TestADeviceGetsOnlyTheAccountsTheHomeChose(t *testing.T) {
	t.Parallel()
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, user(t, 1), "work")
	deviceLogin(t, home.base, user(t, 2), "hidden-play")
	if r := home.cli(t, "chain", "set", "hidden-chain", "gpt-test@"+oauthProvider+":hidden-play"); r.code != 0 {
		t.Fatalf("pluxy chain set: %+v", r)
	}
	if r := home.cli(t, "chain", "set", "smart", "gpt-test@"+oauthProvider+":work", "gpt-test@"+oauthProvider+":hidden-play"); r.code != 0 {
		t.Fatalf("pluxy chain set: %+v", r)
	}
	linkDevice(t, home, dev)
	within(t, 30*time.Second, "a device nobody limited gets everything", func() bool {
		return dev.sources(t)["work"] == "home" && dev.sources(t)["hidden-play"] == "home" && len(dev.chainNames(t)) == 2
	})
	name := home.devices(t).Devices[0].Name
	if r := dev.cli(t, "account", "disable", "hidden-play"); r.code != 0 {
		t.Fatalf("turning off hidden-play here: %+v", r)
	}

	if r := home.cli(t, "device", "accounts", name, "work,nobody"); r.code == 0 || !strings.Contains(r.stderr, "nobody") {
		t.Fatalf("choosing an account the home does not have: %+v", r)
	}
	if r := home.cli(t, "device", "accounts", name, "work"); r.code != 0 || !strings.Contains(r.stdout, "gets only work") {
		t.Fatalf("pluxy device accounts: %+v", r)
	}
	within(t, 30*time.Second, "the account is taken away from the device", func() bool {
		got := dev.sources(t)
		return len(got) == 1 && got["work"] == "home" && len(dev.chainNames(t)) == 1
	})
	if status := chatModel(t, dev, "smart"); status != http.StatusOK {
		t.Errorf("a chat through the chain's step it still has: status %d", status)
	}
	if kept := dev.fromHome(t); strings.Contains(kept, "hidden") {
		t.Errorf("what the device keeps from its home names what was held back:\n%s", kept)
	}
	if d := home.devices(t).Devices[0]; d.LimitedTo == nil || len(*d.LimitedTo) != 1 {
		t.Errorf("GET /devices shows limited_to %v, want [work]", d.LimitedTo)
	}

	if r := home.cli(t, "device", "accounts", name, "work,hidden-play"); r.code != 0 {
		t.Fatalf("sharing hidden-play again: %+v", r)
	}
	within(t, 30*time.Second, "the device gets hidden-play again", func() bool {
		return dev.sources(t)["hidden-play"] == "home"
	})
	if !dev.account(t, "hidden-play").Disabled {
		t.Error("the account this device turned off came back enabled")
	}
	if r := home.cli(t, "device", "accounts", name, "work"); r.code != 0 {
		t.Fatalf("withdrawing hidden-play again: %+v", r)
	}
	within(t, 30*time.Second, "the device drops hidden-play again", func() bool {
		return dev.sources(t)["hidden-play"] == ""
	})

	deviceLogin(t, home.base, user(t, 3), "hidden-later")
	deviceLogin(t, dev.base, user(t, 2), "own")
	within(t, 30*time.Second, "your home takes no account from the device", func() bool {
		return strings.Contains(dev.account(t, "own").NotMoved, "only chosen accounts")
	})
	if got := dev.sources(t); len(got) != 2 || got["own"] != "login" || got["work"] != "home" {
		t.Errorf("the device has %v, want its own account and work", got)
	}
	if got := home.sources(t); len(got) != 3 {
		t.Errorf("the home has %v, want its own three", got)
	}

	if r := home.cli(t, "device", "accounts", name, "all"); r.code != 0 {
		t.Fatalf("pluxy device accounts all: %+v", r)
	}
	within(t, 30*time.Second, "the device gets everything again", func() bool {
		got := dev.sources(t)
		return got["hidden-play"] == "home" && got["hidden-later"] == "home" && got["own"] == ""
	})
	if dev.account(t, "hidden-play").Disabled {
		t.Error("the active account moved to the home inherited an earlier pause")
	}
}

func keyLogin(t *testing.T, base, extension, id string) {
	t.Helper()
	var l loginReply
	if code := manage(t, base, "POST", "/accounts", map[string]any{
		"id": id, "extension": extension, "method": "api_key", "input": map[string]string{"api_key": "sk-" + id},
	}, &l); code != http.StatusAccepted {
		t.Fatalf("adding %s: status %d, %+v", id, code, l.Login)
	}
	within(t, 15*time.Second, "the key is taken", func() bool {
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
		return l.Login.State == "done"
	})
}

func TestHoldingBackAProviderLeavesTheDevicesOwnAccountsWorking(t *testing.T) {
	t.Parallel()
	const private = "acme/private"
	index := bundledRegistry(t, map[string]string{oauthProvider: "oauth/oauth", private: "testext"})
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	bin := buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:]))
	home, dev := startBundledCore(t, bin, index, nil), startBundledCore(t, bin, index, nil)
	for _, c := range []linkCore{home.linkCore, dev.linkCore} {
		for _, id := range []string{oauthProvider, private} {
			if r := c.cli(t, "ext", "install", id); r.code != 0 {
				t.Fatalf("pluxy ext install %s: %+v", id, r)
			}
		}
	}
	packageLogin(t, home.base, user(t, 1), oauthProvider, "work")
	keyLogin(t, home.base, private, "play")
	keyLogin(t, dev.base, private, "mine")
	linkDevice(t, home.linkCore, dev.linkCore)
	within(t, 30*time.Second, "the device follows both extensions", func() bool {
		a, _ := devicePackage(t, dev.base, oauthProvider)
		b, _ := devicePackage(t, dev.base, private)
		return a.Home != "" && b.Home != "" && dev.sources(t)["play"] == "home"
	})

	if r := home.cli(t, "device", "accounts", home.devices(t).Devices[0].ID, "work"); r.code != 0 {
		t.Fatalf("pluxy device accounts: %+v", r)
	}
	within(t, 30*time.Second, "the device is no longer told of the extension that is held back", func() bool {
		a, _ := devicePackage(t, dev.base, oauthProvider)
		b, _ := devicePackage(t, dev.base, private)
		return a.Home != "" && b.Home == ""
	})
	stays := time.Now().Add(3 * time.Second)
	for time.Now().Before(stays) {
		if p, ok := devicePackage(t, dev.base, private); !ok || !p.Enabled {
			t.Fatalf("the extension of the device's own account is now %+v, want it on", p)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got := dev.sources(t); len(got) != 2 || got["mine"] != "login" || got["work"] != "home" {
		t.Fatalf("the device has %v, want its own account and work", got)
	}
}

func TestAComputerThatJoinsWithACodeForChosenAccountsNeverGetsTheOthers(t *testing.T) {
	t.Parallel()
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, user(t, 1), "work")
	deviceLogin(t, home.base, user(t, 2), "hidden-play")
	if r := home.cli(t, "device", "add", "--address", home.base, "--accounts", "nobody"); r.code == 0 || !strings.Contains(r.stderr, "nobody") || strings.Contains(r.stdout, mgmt.JoinCodePrefix) {
		t.Fatalf("a join code for an account the home does not have: %+v", r)
	}
	r := home.cli(t, "device", "add", "--address", home.base, "--accounts", "work", "--json")
	var made mgmt.JoinCodeReply
	if json.Unmarshal([]byte(r.stdout), &made) != nil || made.Join == "" || made.Code.LimitedTo == nil {
		t.Fatalf("pluxy device add --accounts: %+v", r)
	}
	if r := dev.cli(t, "link", made.Join); r.code != 0 {
		t.Fatalf("pluxy link with the code: %+v", r)
	}
	within(t, 30*time.Second, "the computer has the account chosen for its code", func() bool {
		got := dev.sources(t)
		if got["hidden-play"] != "" {
			t.Fatalf("the computer was sent an account held back from it: %v", got)
		}
		return got["work"] == "home"
	})
	if r := home.cli(t, "device", "list"); !strings.Contains(r.stdout, "gets only work") {
		t.Errorf("pluxy device list: %+v", r)
	}
}

func TestADeviceApprovedWithChosenAccountsNeverGetsTheOthers(t *testing.T) {
	t.Parallel()
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, user(t, 1), "work")
	deviceLogin(t, home.base, user(t, 2), "hidden-play")
	if r := home.cli(t, "device", "add"); r.code != 0 {
		t.Fatalf("pluxy device add: %+v", r)
	}
	r := dev.cli(t, "link", home.base, "--no-wait", "--json")
	var s mgmt.LinkStatus
	if json.Unmarshal([]byte(r.stdout), &s) != nil || s.Match == "" {
		t.Fatalf("pluxy link --no-wait: %+v", r)
	}
	if r := home.cli(t, "device", "approve", s.Match, "--accounts", "nobody"); r.code == 0 {
		t.Fatalf("approving with an account the home does not have: %+v", r)
	}
	if r := home.cli(t, "device", "approve", s.Match, "--accounts", "work"); r.code != 0 || !strings.Contains(r.stdout, "gets only work") {
		t.Fatalf("pluxy device approve --accounts: %+v", r)
	}
	within(t, 30*time.Second, "the device has the account chosen for it", func() bool {
		got := dev.sources(t)
		if got["hidden-play"] != "" {
			t.Fatalf("the device was sent an account held back from it: %v", got)
		}
		return got["work"] == "home"
	})
}
