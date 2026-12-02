package core

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func (ix *trustIndex) replaceArchive(archive []byte) {
	ix.t.Helper()
	writeTestFile(ix.t, filepath.Join(ix.dir, "themes.tar.gz"), string(archive))
	ix.entry = themeEntry(archive)
	ix.write()
}

func (h trustHarness) applySetup(t *testing.T, body map[string]any) management.SetupApplyResult {
	t.Helper()
	rec := h.call(t, http.MethodPost, "/setup/apply", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /setup/apply %v: %d %s", body, rec.Code, rec.Body)
	}
	var reply management.SetupApplyReply
	decodeReply(t, rec, &reply)
	if len(reply.Results) != 1 {
		t.Fatalf("results = %+v, want one", reply.Results)
	}
	return reply.Results[0]
}

func (h trustHarness) setupGate(t *testing.T) management.Gate {
	t.Helper()
	res := h.applySetup(t, map[string]any{"picks": []string{"acme/themes"}})
	if res.Status != management.SetupApplyUnverified || res.Gate == nil || res.Package != nil || res.Gate.SHA256 == "" || res.Gate.Version == "" {
		t.Fatalf("a pick without a consent: %+v, want unverified with its gate", res)
	}
	if got := h.packages(t); len(got) != 0 {
		t.Fatalf("a gated pick installed %+v", got)
	}
	return *res.Gate
}

func TestSetupInstallsAnUnverifiedPickOnItsConsent(t *testing.T) {
	ix := newTrustIndex(t, true, nil)
	h := startTrustCore(t, Options{}, trustRegistry{"home", ix.path})
	gate := h.setupGate(t)

	res := h.applySetup(t, map[string]any{
		"picks":    []string{"acme/themes"},
		"consents": []map[string]string{{"id": "acme/themes", "version": gate.Version, "expect_sha256": gate.SHA256}},
	})
	if res.Status != management.SetupApplyDone || res.Package == nil || res.Package.Tier != "unverified" || res.Package.SHA256 != gate.SHA256 {
		t.Fatalf("a pick with its consent: %+v, want done as unverified with the gate's digest", res)
	}
	if got := h.packages(t); len(got) != 1 || !got[0].Enabled {
		t.Errorf("GET /packages = %+v, want the pick installed and enabled", got)
	}
}

func TestSetupRefusesAConsentedPickWhoseReleaseChanged(t *testing.T) {
	ix := newTrustIndex(t, true, nil)
	h := startTrustCore(t, Options{}, trustRegistry{"home", ix.path})
	gate := h.setupGate(t)

	swapped := themeArchiveNamed(t, gate.Version, "Dawn")
	if sha256Of(swapped) == gate.SHA256 {
		t.Fatal("the swapped archive has the shown digest")
	}
	ix.replaceArchive(swapped)

	res := h.applySetup(t, map[string]any{
		"picks":    []string{"acme/themes"},
		"consents": []map[string]string{{"id": "acme/themes", "version": gate.Version, "expect_sha256": gate.SHA256}},
	})
	if res.Status != management.SetupApplyError || res.Package != nil || res.Gate != nil {
		t.Fatalf("a consented pick after its release changed: %+v, want an error and nothing installed", res)
	}
	for _, want := range []string{"registry home", "acme/themes " + gate.Version, "Nothing was installed"} {
		if !strings.Contains(res.Error, want) {
			t.Errorf("error = %q, want it to say %q", res.Error, want)
		}
	}
	if strings.Contains(res.Error, gate.SHA256) || strings.Contains(res.Error, sha256Of(swapped)) {
		t.Errorf("error = %q, want no digest", res.Error)
	}
	if got := h.packages(t); len(got) != 0 {
		t.Fatalf("a refused pick installed %+v", got)
	}
	if _, err := os.Stat(filepath.Join(h.pkgDir, "acme")); !os.IsNotExist(err) {
		t.Errorf("a refused pick left files: %v", err)
	}
	if left, err := os.ReadDir(filepath.Join(h.pkgDir, ".staging")); err == nil && len(left) != 0 {
		t.Errorf("a refused pick staged %v", left)
	}
}

func TestSetupRefusesBadConsentsBeforeInstallingAnything(t *testing.T) {
	ix := newTrustIndex(t, true, nil)
	h := startTrustCore(t, Options{}, trustRegistry{"home", ix.path})
	gate := h.setupGate(t)
	good := map[string]string{"id": "acme/themes", "version": gate.Version, "expect_sha256": gate.SHA256}
	with := func(key, value string) map[string]string {
		c := map[string]string{}
		for k, v := range good {
			c[k] = v
		}
		c[key] = value
		return c
	}
	for name, c := range map[string]struct {
		consents []map[string]string
		want     string
	}{
		"an id that is not a pick":  {[]map[string]string{with("id", "acme/other")}, "is not one of picks"},
		"two consents for one id":   {[]map[string]string{good, good}, "more than one consent"},
		"no digest":                 {[]map[string]string{with("expect_sha256", "")}, "64 lowercase hex"},
		"a short digest":            {[]map[string]string{with("expect_sha256", gate.SHA256[:63])}, "64 lowercase hex"},
		"an upper-case digest":      {[]map[string]string{with("expect_sha256", strings.ToUpper(gate.SHA256))}, "64 lowercase hex"},
		"a digest that is not hex":  {[]map[string]string{with("expect_sha256", strings.Repeat("g", 64))}, "64 lowercase hex"},
		"a version that is invalid": {[]map[string]string{with("version", "1.0/../x")}, "not a valid version"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := h.call(t, http.MethodPost, "/setup/apply", map[string]any{"picks": []string{"acme/themes"}, "consents": c.consents})
			if rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" || !strings.Contains(rec.Body.String(), c.want) {
				t.Fatalf("POST /setup/apply: %d %s, want 400 invalid_request saying %q", rec.Code, rec.Body, c.want)
			}
			if got := h.packages(t); len(got) != 0 {
				t.Fatalf("a refused request installed %+v", got)
			}
		})
	}

	rec := h.call(t, http.MethodPost, "/setup/apply", map[string]any{"picks": []string{"acme/themes"}, "consents": []map[string]string{{"id": "acme/themes", "expect_sha256": gate.SHA256}}})
	if rec.Code != http.StatusOK {
		t.Errorf("a consent with no version: %d %s, want it accepted", rec.Code, rec.Body)
	}
}
