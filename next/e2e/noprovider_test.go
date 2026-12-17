package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

func TestAnAccountWhoseExtensionIsGoneIsNoProviderAndComesBackWithIt(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	index := bundledRegistry(t, map[string]string{oauthProvider: "oauth/oauth"})
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	dev := startDeviceWithoutProvider(t, buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:])), index)
	if r := dev.cli(t, "ext", "install", oauthProvider); r.code != 0 {
		t.Fatalf("pluxy ext install %s: %+v", oauthProvider, r)
	}
	deviceLogin(t, dev.base, srv, "work")
	if state, _, why := dev.healthOf(t, "work"); state != "ok" {
		t.Fatalf("health %q (%s) with the extension installed, want ok", state, why)
	}

	if r := dev.cli(t, "ext", "disable", oauthProvider); r.code != 0 {
		t.Fatalf("pluxy ext disable: %+v", r)
	}
	within(t, 10*time.Second, "the account says its extension is turned off", func() bool {
		state, action, why := dev.healthOf(t, "work")
		return state == "no_provider" && action == "enable_extension" && strings.Contains(why, "turned off")
	})
	if r := dev.cli(t, "ext", "enable", oauthProvider); r.code != 0 {
		t.Fatalf("pluxy ext enable: %+v", r)
	}
	within(t, 10*time.Second, "the account is ok again", func() bool {
		state, _, _ := dev.healthOf(t, "work")
		return state == "ok"
	})

	if r := dev.cli(t, "ext", "remove", oauthProvider); r.code != 0 {
		t.Fatalf("pluxy ext remove: %+v", r)
	}
	within(t, 10*time.Second, "the account says its extension is not installed", func() bool {
		state, action, why := dev.healthOf(t, "work")
		return state == "no_provider" && action == "install_extension" && strings.Contains(why, oauthProvider) && strings.Contains(why, "not installed")
	})
	list := dev.cli(t, "account", "list")
	if row := lineWith(list.stdout, "work"); list.code != 0 || !strings.Contains(row, "no_provider") || !strings.Contains(row, "pluxy ext install "+oauthProvider) {
		t.Errorf("pluxy account list: %s", list)
	}

	if r := dev.cli(t, "ext", "install", oauthProvider); r.code != 0 {
		t.Fatalf("pluxy ext install again: %+v", r)
	}
	within(t, 10*time.Second, "the account is ok once the extension is back", func() bool {
		state, _, _ := dev.healthOf(t, "work")
		return state == "ok"
	})
}
