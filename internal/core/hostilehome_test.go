package core

import (
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/management"
)

func TestAHomeGetsNoCodeOntoADeviceThatTheDeviceDoesNotVouchFor(t *testing.T) {
	restore := lentInstallRetry
	t.Cleanup(func() { lentInstallRetry = restore })
	lentInstallRetry = 50 * time.Millisecond
	trusted, stranger := newKeyPair(t), newKeyPair(t)
	trust := func(h trustHarness) {
		h.expect(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": trusted.Public}, http.StatusOK)
	}
	for name, tc := range map[string]struct {
		installed string
		before    *packages.KeyPair
		offered   *packages.KeyPair
		wanted    string
		revoke    string
	}{
		"unsigned":                                      {wanted: "1.0.0"},
		"signed by a stranger":                          {offered: &stranger, wanted: "1.0.0"},
		"newer than an accepted unsigned one":           {installed: "1.0.0", wanted: "1.1.0"},
		"older than an accepted unsigned one":           {installed: "1.1.0", wanted: "1.0.0"},
		"newer, from a signer who was replaced":         {installed: "1.0.0", before: &trusted, offered: &stranger, wanted: "1.1.0"},
		"older, from a signer who was replaced":         {installed: "1.1.0", before: &trusted, offered: &stranger, wanted: "1.0.0"},
		"newer, after the signature was taken away":     {installed: "1.0.0", before: &trusted, wanted: "1.1.0"},
		"older and verified, but revoked by its signer": {installed: "1.1.0", before: &trusted, offered: &trusted, wanted: "1.0.0", revoke: "1.0.0"},
	} {
		t.Run(name, func(t *testing.T) {
			reg := newVersionedRegistry(t)
			reg.key, reg.tier = tc.before, packages.TierVerified
			reg.publish("1.1.0", "1.0.0")
			h := startUpkeepCore(t, homeRegistry(reg), nil)
			trust(h)
			if tc.installed != "" {
				h.installThemes(t, tc.installed)
			}
			reg.key = tc.offered
			if tc.revoke != "" {
				reg.revoked = []map[string]any{{"id": themesID, "versions": []string{tc.revoke}, "reason": "a hole"}}
			}
			reg.publish("1.1.0", "1.0.0")
			c := restartLinked(t, h.c, homeAt(tc.wanted))
			lendTo(t, c, themesID)
			waitUntil(t, "the device to turn the offer down", func() bool { return c.lentProviders.gaveUp(themesID) })
			settle(c)
			if v := themesVersion(c); v != tc.installed {
				t.Fatalf("the home got %q onto a device that ran %q", v, tc.installed)
			}
		})
	}
}

func TestAnOfferChangedAfterThePersonAcceptedItIsNotInstalled(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	h := lentThemesFrom(t, "1.0.0", packages.Source{Kind: packages.SourceURL, ID: themesID, URL: reg.path})
	waitUntil(t, "the device to say it needs a person's OK", func() bool { return h.lacks(t).State == management.ProviderNeedsOK })
	h.expect(t, http.MethodPost, "/link/providers", nil, http.StatusAccepted)
	waitUntil(t, "the device to show what it would install", func() bool { return h.lacks(t).Gate != nil })
	accepted := h.lacks(t).Gate.SHA256
	reg.theme = "Changed"
	reg.publish("1.0.0")
	since := h.c.lentProviders.failedAt(themesID)
	h.expect(t, http.MethodPost, "/link/providers", management.InstallProvidersRequest{Allow: []management.ProviderConsent{{ID: themesID, SHA256: accepted}}}, http.StatusAccepted)
	waitUntil(t, "the device to answer the consent", func() bool { return h.c.lentProviders.failedAt(themesID).After(since) })
	settle(h.c)
	if _, ok := h.c.cur.Load().pkgs[themesID]; ok {
		t.Fatal("the device installed files nobody accepted")
	}
}
