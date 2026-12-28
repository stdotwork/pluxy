package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/management"
)

func TestInstallArgumentIsAPathOnlyWhenItLooksLikeOne(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.MkdirAll(filepath.Join("dist", "acme"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("dist", "acme-1.0.0.tgz"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for arg, path := range map[string]bool{
		"acme/foo.tgz":        false,
		"acme/foo.tar.gz":     false,
		"acme/foo@1.0.tgz":    false,
		"acme/themes":         false,
		"dist/acme-1.0.0.tgz": true,
		"dist/acme":           true,
		"./acme/foo.tgz":      true,
		"foo.tar.gz":          true,
		"/abs/acme/foo":       true,
	} {
		if got := isPathArg(arg); got != path {
			t.Errorf("isPathArg(%q) = %v, want %v", arg, got, path)
		}
	}
}

func TestInstallWaitsLongerThanCoresDownloadLimits(t *testing.T) {
	short := &management.Client{URL: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: 2 * time.Minute}}
	long := withInstallTimeout(short)
	for name, limit := range map[string]time.Duration{"download": packages.DownloadTimeout, "clone": packages.GitTimeout} {
		if long.HTTP.Timeout <= limit {
			t.Errorf("ext install waits %s, no longer than core's %s limit of %s", long.HTTP.Timeout, name, limit)
		}
	}
	if short.HTTP.Timeout != 2*time.Minute {
		t.Errorf("the other commands' timeout changed to %s", short.HTTP.Timeout)
	}
}

func TestLocalInstallKeepsTheRequestedVersionThroughConsent(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "themes.tgz")
	if err := os.WriteFile(file, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	const digest = "5b5f1d0c5b0a4a9a8f4e8d5d3c9d3a1f0e7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d"
	for _, tc := range []struct{ command, path string }{{"install", dir}, {"try", file}} {
		t.Run(tc.command, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req management.InstallRequest
				if tc.path == file {
					if r.URL.Path != management.Prefix+"/packages/upload" {
						t.Errorf("unexpected upload route %s", r.URL.Path)
					}
					req.Version = r.URL.Query().Get("version")
					req.AllowUnverified = r.URL.Query().Get("allow_unverified") == "true"
				} else if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if req.Version != "1.1.0" {
					t.Errorf("requested version %q with allow_unverified=%t, want 1.1.0", req.Version, req.AllowUnverified)
				}
				if !req.AllowUnverified {
					w.WriteHeader(http.StatusConflict)
					json.NewEncoder(w).Encode(management.GateReply{
						Error: map[string]string{"code": "unverified", "message": "unverified"},
						Gate:  packages.Gate{ID: "acme/themes", Version: "1.0.0", SHA256: digest},
					})
					return
				}
				w.WriteHeader(http.StatusUnprocessableEntity)
				w.Write([]byte(`{"error":{"code":"refused","message":"manifest version mismatch"}}`))
			}))
			defer srv.Close()
			var errOut bytes.Buffer
			code := runCoreAt(srv.URL, &bytes.Buffer{}, &errOut, false, "ext", tc.command, tc.path, "acme/themes@1.1.0", "--sha256", digest)
			if code != exitChange || !strings.Contains(errOut.String(), "manifest version mismatch") {
				t.Errorf("exit %d, stderr %q", code, errOut.String())
			}
		})
	}
}

func TestConsentedInstallRetriesWithTheReleaseAndDigestThatWereShown(t *testing.T) {
	const shown = "5b5f1d0c5b0a4a9a8f4e8d5d3c9d3a1f0e7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d"
	for name, c := range map[string]struct {
		gateVersion string
		want        management.InstallRequest
	}{
		"gate names the release": {"1.4.0", management.InstallRequest{ID: "acme/themes", Version: "1.4.0", ExpectSHA256: shown, AllowUnverified: true}},
		"gate names no release":  {"", management.InstallRequest{ID: "acme/themes", ExpectSHA256: shown, AllowUnverified: true}},
	} {
		t.Run(name, func(t *testing.T) {
			var bodies []management.InstallRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method+" "+r.URL.Path != "POST /v0/management/packages" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var req management.InstallRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Errorf("request body: %v", err)
				}
				bodies = append(bodies, req)
				if !req.AllowUnverified {
					w.WriteHeader(http.StatusConflict)
					json.NewEncoder(w).Encode(management.GateReply{
						Error: map[string]string{"code": "unverified", "message": "unverified"},
						Gate: packages.Gate{ID: "acme/themes", Version: c.gateVersion, SHA256: shown, Size: 1234, Tier: packages.TierUnverified,
							Source: packages.Source{Kind: packages.SourceRegistry, Registry: "home"}, Notice: packages.UnverifiedNotice},
					})
					return
				}
				w.Write([]byte(`{"package":{"id":"acme/themes","version":"1.4.0","state":"enabled","source":{"kind":"registry","registry":"home"}}}` + "\n"))
			}))
			defer srv.Close()
			env := func(k string) string {
				return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
			}
			var out, errOut bytes.Buffer
			code := runCLIWithInput([]string{"ext", "install", "acme/themes"}, strings.NewReader("y\n"), &out, &errOut, env, true)
			if code != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
			}
			if len(bodies) != 2 {
				t.Fatalf("core got %d install requests, want the first and one retry: %+v", len(bodies), bodies)
			}
			if bodies[0].AllowUnverified || bodies[0].ExpectSHA256 != "" || bodies[0].Version != "" {
				t.Errorf("first request = %+v, want a plain request by ID", bodies[0])
			}
			if got := bodies[1]; got.ID != c.want.ID || got.Version != c.want.Version || got.ExpectSHA256 != c.want.ExpectSHA256 || got.AllowUnverified != c.want.AllowUnverified {
				t.Errorf("retry = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestGateOfATrustedKeysRegistryDoesNotSayTheKeyIsUntrusted(t *testing.T) {
	for name, c := range map[string]struct {
		gate      packages.Gate
		want, not string
	}{
		"trusted key, entry not vouched for": {packages.Gate{SignedBy: "acme"}, "signed by the key acme, which this core trusts, but the registry does not mark this package as verified", "does not trust"},
		"untrusted key":                      {packages.Gate{KeyID: "k1abc"}, "Signed by the key k1abc, which this core does not trust", "does not mark"},
	} {
		t.Run(name, func(t *testing.T) {
			g := c.gate
			g.ID, g.Version, g.Tier, g.Notice = "acme/themes", "1.0.0", packages.TierUnverified, packages.UnverifiedNotice
			g.Source = packages.Source{Kind: packages.SourceRegistry, Registry: "home"}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(management.GateReply{Error: map[string]string{"code": "unverified", "message": "unverified"}, Gate: g})
			}))
			defer srv.Close()
			env := func(k string) string {
				return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
			}
			var out, errOut bytes.Buffer
			if code := runCLIWithInput([]string{"ext", "install", "acme/themes"}, strings.NewReader(""), &out, &errOut, env, false); code == 0 {
				t.Fatalf("an unconsented install exited 0: stdout %q stderr %q", out.String(), errOut.String())
			}
			if !strings.Contains(errOut.String(), c.want) || strings.Contains(errOut.String(), c.not) {
				t.Errorf("stderr = %q, want it to say %q and not %q", errOut.String(), c.want, c.not)
			}
		})
	}
}
