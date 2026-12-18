package e2e

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

const oauthProvider = "example/oauth"

func startDeviceWithoutProvider(t *testing.T, bin, bundled string) linkCore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	cfg, err := json.Marshal(map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := runCoreBin(t, bin, path, "-bundled", bundled)
	return linkCore{base: base, state: filepath.Join(filepath.Dir(path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
}

func (c linkCore) healthOf(t *testing.T, id string) (state, action, why string) {
	t.Helper()
	var list struct {
		Accounts []struct {
			ID     string
			Health struct{ State, Action, Why string }
		}
	}
	if code := manage(t, c.base, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK {
		t.Fatalf("GET /accounts: %d", code)
	}
	for _, a := range list.Accounts {
		if a.ID == id {
			return a.Health.State, a.Health.Action, a.Health.Why
		}
	}
	return "", "", ""
}

func TestADeviceInstallsTheBundledProviderOfAnAccountItsHomeLends(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")

	index := bundledRegistry(t, map[string]string{oauthProvider: "oauth/oauth"})
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	dev := startDeviceWithoutProvider(t, buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:])), index)
	if pkgs := installedPackages(t, dev.base); len(pkgs) != 0 {
		t.Fatalf("the device starts with packages: %+v", pkgs)
	}

	linkDevice(t, home, dev)
	within(t, 30*time.Second, "the device serves the home's account", func() bool {
		return plainChat(t, dev) == http.StatusOK
	})
	pkgs := installedPackages(t, dev.base)
	if len(pkgs) != 1 || pkgs[0].ID != oauthProvider || pkgs[0].Tier != "bundled" || !pkgs[0].Enabled {
		t.Fatalf("the device's packages: %+v, want %s installed from what comes with pluxy", pkgs, oauthProvider)
	}
	if state, _, why := dev.healthOf(t, "work"); state != "ok" {
		t.Errorf("the lent account's health is %q (%s), want ok", state, why)
	}
	within(t, 10*time.Second, "the home lists no missing provider, and the provider among the device's packages", func() bool {
		d := home.devices(t).Devices
		return len(d) == 1 && d[0].Online && len(d[0].MissingProviders) == 0 && d[0].Status != nil &&
			slices.ContainsFunc(d[0].Status.Packages, func(p mgmt.DevicePackage) bool { return p.ID == oauthProvider })
	})
}

func plainChatText(t *testing.T, c linkCore) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp := post(t, ctx, c.base, clientKey, plainBody)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestADeviceThatCannotInstallALentProviderSaysSoAndTheHomeKnows(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")

	dev := startDeviceWithoutProvider(t, filepath.Join(binDir, "pluxy"), bundledRegistry(t, map[string]string{oauthProvider: "oauth/oauth"}))
	linkDevice(t, home, dev)

	within(t, 15*time.Second, "the device says why it cannot install the account's provider", func() bool {
		state, _, why := dev.healthOf(t, "work")
		return state == "no_provider" && strings.Contains(why, "vouch")
	})
	state, action, why := dev.healthOf(t, "work")
	if action != "install_extension" || !strings.Contains(why, oauthProvider) || !strings.Contains(why, "vouch") {
		t.Errorf("health %q, action %q, why %q: want install_extension and a why that names %s", state, action, why, oauthProvider)
	}
	list := dev.cli(t, "account", "list")
	if row := lineWith(list.stdout, "work"); list.code != 0 || !strings.Contains(row, "no_provider") || !strings.Contains(row, "pluxy ext install "+oauthProvider) {
		t.Errorf("pluxy account list on the device: %s", list)
	}
	if pkgs := installedPackages(t, dev.base); len(pkgs) != 0 {
		t.Fatalf("the device installed what pluxy does not vouch for: %+v", pkgs)
	}
	status, reply := plainChatText(t, dev)
	t.Logf("the device's reply to a request without the provider: %d %s", status, reply)
	if status != http.StatusNotFound || !strings.Contains(reply, "account work waits for its provider") || !strings.Contains(reply, "pluxy ext install "+oauthProvider) {
		t.Errorf("the device's reply: %d %s, want 404 naming account work and pluxy ext install %s", status, reply, oauthProvider)
	}

	within(t, 10*time.Second, "the home lists the provider the device lacks", func() bool {
		d := home.devices(t).Devices
		return len(d) == 1 && slices.Equal(d[0].MissingProviders, []string{oauthProvider})
	})
	if r := home.cli(t, "device", "list"); r.code != 0 || !strings.Contains(r.stdout, oauthProvider) {
		t.Errorf("pluxy device list on the home: %s", r)
	}

	if r := runCLIAgreeing(t, dev.env, "ext", "install", oauthProvider); r.code != 0 {
		t.Fatalf("pluxy ext install %s: %s", oauthProvider, r)
	}
	within(t, 20*time.Second, "the device serves the account once the person installed the provider", func() bool {
		return plainChat(t, dev) == http.StatusOK
	})
	within(t, 10*time.Second, "the home lists no missing provider any more", func() bool {
		d := home.devices(t).Devices
		return len(d) == 1 && len(d[0].MissingProviders) == 0
	})
}
