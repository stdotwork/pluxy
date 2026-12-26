package core

import (
	"net/http"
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
