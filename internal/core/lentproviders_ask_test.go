package core

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/management"
)

func lentThemesFrom(t *testing.T, version string, src packages.Source) trustHarness {
	t.Helper()
	h := startUpkeepCore(t, map[string]any{}, nil)
	h.c = restartLinked(t, h.c, link.HomePackage{ID: themesID, Enabled: true, Version: version, Source: src})
	h.h = h.c.Management()
	lendTo(t, h.c, themesID)
	return h
}

func (h trustHarness) lacks(t *testing.T) management.MissingProvider {
	t.Helper()
	var s management.LinkStatus
	decodeReply(t, h.expect(t, http.MethodGet, "/link", nil, http.StatusOK), &s)
	if len(s.Providers) != 1 {
		return management.MissingProvider{}
	}
	return s.Providers[0]
}

func TestADeviceInstallsAProviderFromElsewhereOnlyOnceAPersonThereAcceptedIt(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	h := lentThemesFrom(t, "1.0.0", packages.Source{Kind: packages.SourceURL, ID: themesID, URL: reg.path})
	waitUntil(t, "the device to say it needs a person's OK", func() bool { return h.lacks(t).State == management.ProviderNeedsOK })
	if m := h.lacks(t); m.Gate != nil {
		t.Fatalf("the device read a package from elsewhere before anyone asked: %+v", m)
	}
	h.c.lentProviders.installNow(nil, false)
	settle(h.c)
	if m := h.lacks(t); m.Gate != nil {
		t.Fatalf("the device read a package from elsewhere because the home asked: %+v", m)
	}

	h.expect(t, http.MethodPost, "/link/providers", nil, http.StatusAccepted)
	waitUntil(t, "the device to show what it would install", func() bool { return h.lacks(t).Gate != nil })
	gate := h.lacks(t).Gate
	if gate.Title == "" || gate.Version != "1.0.0" || gate.SHA256 == "" {
		t.Fatalf("the device shows %+v, want the package's title, version and digest", gate)
	}
	settle(h.c)
	if _, ok := h.c.cur.Load().pkgs[themesID]; ok {
		t.Fatal("the device installed an unverified package nobody accepted")
	}
	h.expect(t, http.MethodPost, "/link/providers", management.InstallProvidersRequest{Allow: []management.ProviderConsent{{ID: themesID, SHA256: "other"}}}, http.StatusConflict)
	h.expect(t, http.MethodPost, "/link/providers", management.InstallProvidersRequest{Allow: []management.ProviderConsent{{ID: themesID, SHA256: gate.SHA256}}}, http.StatusAccepted)
	waitUntil(t, "the device to install the accepted package", func() bool { return h.c.cur.Load().pkgs[themesID].Enabled })
}

func TestADeviceAsksAgainWhenHomeChangesTheVersionBeforeInstallation(t *testing.T) {
	busy := homePackage("acme/busy", true)
	reg := newVersionedRegistry(t)
	reg.publish("1.1.0", "1.0.0")
	h, downloads, _ := startSlowLentDevice(t, busy.ID)
	home := startLinkCore(t)
	linkCores(t, home, h.c)
	offer := func(version string, others ...link.HomePackage) {
		t.Helper()
		p := homeAt(version)
		p.Source = packages.Source{Kind: packages.SourceURL, ID: themesID, URL: reg.path}
		pkgs := append([]link.HomePackage{p}, others...)
		home.home.ShareSettings(link.HomeSettings{Config: []byte(`{"routing":{}}`), Packages: pkgs})
		waitUntil(t, "the device to receive "+version, func() bool {
			return slices.Equal(h.c.node.HomeSettings().Packages, pkgs)
		})
	}
	allow := func(sum string, status int) {
		t.Helper()
		h.expect(t, http.MethodPost, "/link/providers", management.InstallProvidersRequest{Allow: []management.ProviderConsent{{ID: themesID, SHA256: sum}}}, status)
	}
	waitForState := func(state string) {
		t.Helper()
		waitUntil(t, "both computers to report "+state, func() bool {
			devices := devicesOf(t, home).Devices
			return len(devices) == 1 && len(devices[0].Providers) == 1 &&
				devices[0].Providers[0].State == state && h.lacks(t).State == state
		})
	}

	offer("1.0.0")
	lendTo(t, h.c, themesID)
	waitUntil(t, "the device to ask for permission", func() bool { return h.lacks(t).State == management.ProviderNeedsOK })
	h.expect(t, http.MethodPost, "/link/providers", nil, http.StatusAccepted)
	waitUntil(t, "the first offer", func() bool { return h.lacks(t).Gate != nil })
	first := h.lacks(t).Gate
	if first.Version != "1.0.0" || first.SHA256 == "" {
		t.Fatalf("first offer = %+v", first)
	}

	offer("1.0.0", busy)
	waitUntil(t, "the installer to be busy with another download", func() bool { return downloads.seen(&downloads.started, busy.ID) })
	allow(first.SHA256, http.StatusAccepted)
	waitForState(management.ProviderQueued)
	offer("1.1.0", busy)
	downloads.release[busy.ID]()
	waitForState(management.ProviderNeedsOK)
	if m := h.lacks(t); m.Gate != nil || themesVersion(h.c) != "" {
		t.Fatalf("the device reused the first request for another version: %+v", m)
	}
	allow(first.SHA256, http.StatusConflict)

	h.expect(t, http.MethodPost, "/link/providers", nil, http.StatusAccepted)
	waitUntil(t, "the new offer", func() bool { return h.lacks(t).Gate != nil })
	second := h.lacks(t).Gate
	if second.Version != "1.1.0" || second.SHA256 == "" || second.SHA256 == first.SHA256 {
		t.Fatalf("second offer = %+v", second)
	}
	allow(first.SHA256, http.StatusConflict)
	allow(second.SHA256, http.StatusAccepted)
	waitUntil(t, "the device to install the newly accepted version", func() bool { return themesVersion(h.c) == "1.1.0" })
}

func TestReconnectKeepsThePromptAfterAnApprovedDownloadFails(t *testing.T) {
	restore := lentFirstRetry
	t.Cleanup(func() { lentFirstRetry = restore })
	lentFirstRetry = 0
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	h := lentThemesFrom(t, "1.0.0", packages.Source{Kind: packages.SourceURL, ID: themesID, URL: reg.path})
	waitUntil(t, "the device to ask for permission", func() bool { return h.lacks(t).State == management.ProviderNeedsOK })
	h.expect(t, http.MethodPost, "/link/providers", nil, http.StatusAccepted)
	waitUntil(t, "the device to show the offer", func() bool { return h.lacks(t).Gate != nil })
	sum := h.lacks(t).Gate.SHA256
	allow := management.InstallProvidersRequest{Allow: []management.ProviderConsent{{ID: themesID, SHA256: sum}}}
	if err := os.Rename(reg.path, reg.path+".offline"); err != nil {
		t.Fatal(err)
	}
	h.expect(t, http.MethodPost, "/link/providers", allow, http.StatusAccepted)
	waitUntil(t, "the failed download to return the prompt", func() bool { return h.lacks(t).Gate != nil })
	if err := os.Rename(reg.path+".offline", reg.path); err != nil {
		t.Fatal(err)
	}
	h.c.lentProviders.online()
	h.expect(t, http.MethodPost, "/link/providers", nil, http.StatusAccepted)
	if m := h.lacks(t); m.State != management.ProviderNeedsOK || m.Gate == nil || m.Gate.SHA256 != sum || m.Why == "" || m.RetryAt != nil {
		t.Fatalf("after reconnect the device reports %+v, want the prompt and the reason it failed", m)
	}
	if health := lentHealth(t, h); !strings.Contains(health.Why, "pluxy link providers") || strings.Contains(health.Why, "tries again") {
		t.Fatalf("account health = %+v, want the review command without a promised retry", health)
	}
	h.expect(t, http.MethodPost, "/link/providers", allow, http.StatusAccepted)
	waitUntil(t, "the device to install after approval", func() bool { return themesVersion(h.c) == "1.0.0" })
}

func TestADeviceSaysWhatKeepsItFromInstallingAProvider(t *testing.T) {
	bundled := packages.Source{Kind: packages.SourceRegistry, ID: themesID, Registry: "bundled"}
	for name, c := range map[string]struct {
		src     packages.Source
		bundled bool
		want    string
	}{
		"the home's file":           {packages.Source{}, false, management.ProviderUnavailable},
		"no packages of its own":    {bundled, false, management.ProviderUnavailable},
		"an older pluxy than homes": {bundled, true, management.ProviderNeedsUpdate},
	} {
		t.Run(name, func(t *testing.T) {
			h := lentThemesFrom(t, "", c.src)
			if c.bundled {
				h.c.Stop()
				h.c.opts.Bundled, h.c.opts.BundledDigest = bundledThemesAs(t, "acme/other")
				next, err := Start(h.c.opts)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(next.Stop)
				h.c, h.h = next, next.Management()
				lendTo(t, h.c, themesID)
			}
			waitUntil(t, "the device to give up", func() bool { return h.lacks(t).State == c.want })
			if m := h.lacks(t); m.Why == "" {
				t.Errorf("%+v says no reason", m)
			}
		})
	}
}

func TestAPackageTheHomeRunsCanBeInstalledByHandOnADeviceThatLacksIt(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	h := lentThemesFrom(t, "1.0.0", packages.Source{})
	h.expect(t, http.MethodPost, "/packages", map[string]any{"source": map[string]string{"kind": "url", "id": themesID, "url": reg.path}, "allow_unverified": true, "enable": true}, http.StatusOK)
}
