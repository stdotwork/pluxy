package core

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
)

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func writeFileAtomic(path string, b []byte) error {
	return writeFileAtomicIf(path, b, nil)
}

func TestWriteFileAtomicKeepsPermissions(t *testing.T) {
	for _, mode := range []os.FileMode{0o600, 0o640} {
		t.Run(mode.String(), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			if runtime.GOOS == "windows" && mode == 0o600 {
				if err := private.WritePath(path, []byte("old"), private.WriteOptions{Mode: mode}); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(path, []byte("old"), mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, mode); err != nil {
					t.Fatal(err)
				}
			}
			if err := writeFileAtomic(path, []byte("new contents")); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != "new contents" {
				t.Fatalf("contents = %q, %v", b, err)
			}
			if runtime.GOOS == "windows" {
				if got, err := testenv.PrivateFile(path); err != nil || got != (mode == 0o600) {
					t.Errorf("private = %v, %v; the file was private before: %v", got, err, mode == 0o600)
				}
			} else if fi, err := os.Stat(path); err != nil {
				t.Fatal(err)
			} else if fi.Mode().Perm() != mode {
				t.Errorf("mode = %v, want %v", fi.Mode().Perm(), mode)
			}
			if names := dirNames(t, dir); len(names) != 1 || names[0] != "config.json" {
				t.Errorf("folder holds %v, want only config.json", names)
			}
		})
	}
}

func TestWriteFileAtomicWritesThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	realDir, linkDir := filepath.Join(dir, "real"), filepath.Join(dir, "links")
	for _, d := range []string{realDir, linkDir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(realDir, "config.json")
	link := filepath.Join(linkDir, "config.json")
	if err := os.WriteFile(target, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if err := writeFileAtomic(link, []byte("through the link")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a regular file")
	}
	if dest, err := os.Readlink(link); err != nil || dest != target {
		t.Errorf("link points to %q, %v; want %q", dest, err, target)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "through the link" {
		t.Errorf("target holds %q, %v", b, err)
	}
	if fi, err := os.Stat(target); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o640 {
		t.Errorf("target mode = %v, %v; want 0640", fi.Mode().Perm(), err)
	}
	if names := dirNames(t, realDir); len(names) != 1 {
		t.Errorf("target folder holds %v", names)
	}
	if names := dirNames(t, linkDir); len(names) != 1 {
		t.Errorf("link folder holds %v", names)
	}
}

func TestWriteFileAtomicFailureLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := writeFileAtomic(filepath.Join(dir, "missing.json"), []byte("x")); err == nil {
		t.Error("writing a file that is not there succeeded")
	}
	if names := dirNames(t, dir); len(names) != 0 {
		t.Errorf("folder holds %v, want nothing", names)
	}
}

func TestWriteFileAtomicRemovesTempFileOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config.json")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(target, []byte("x")); err == nil {
		t.Fatal("replacing a folder with a file succeeded")
	}
	if names := dirNames(t, dir); len(names) != 1 || names[0] != "config.json" {
		t.Errorf("folder holds %v, want only config.json", names)
	}
}

func safeCore(t *testing.T, cfg string) (*Core, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, path
}

const safeConfig = `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-management-key"}` + "\n"

func TestWriteConfigKeepsAnotherProgramsWrite(t *testing.T) {
	c, path := safeCore(t, safeConfig)
	other := strings.Replace(safeConfig, "fake-client-key-1", "written-by-an-editor", 1)
	before := c.Status()
	err := c.WriteConfig("test", func(cur []byte) ([]byte, error) {
		if err := os.WriteFile(path, []byte(other), 0o600); err != nil {
			t.Fatal(err)
		}
		return append(cur, ' '), nil
	})
	var ee *editError
	if !errors.As(err, &ee) || ee.status != http.StatusConflict {
		t.Fatalf("WriteConfig = %v, want a conflict", err)
	}
	if got, _ := os.ReadFile(path); string(got) != other {
		t.Errorf("the other program's write was lost: %s", got)
	}
	if after := c.Status(); after.Active != before.Active || after.Desired != before.Desired {
		t.Errorf("revisions changed: %+v, were %+v", after, before)
	}
}

func TestRefusedChangeLogsNoSecret(t *testing.T) {
	c, _ := safeCore(t, safeConfig)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	err := c.WriteConfig("test", func(cur []byte) ([]byte, error) {
		return []byte(strings.Replace(string(cur), `"management_key"`, `"routing": {"strategy": "fake-client-key-1"}, "management_key"`, 1)), nil
	})
	if err == nil || !strings.Contains(err.Error(), "fake-client-key-1") {
		t.Fatalf("WriteConfig = %v, want a refusal that names the strategy", err)
	}
	if !strings.Contains(buf.String(), "refused") || strings.Contains(buf.String(), "fake-client-key-1") {
		t.Errorf("log: %s", buf.String())
	}
}

func TestRefusedSettingsReplyShowsNoFileSecret(t *testing.T) {
	c, _ := safeCore(t, `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-management-key",
		"extension": {"manifest": "missing.json", "accounts": [{"id": "a", "credential": {"kind": "api_key", "api_key": "fake-provider-secret"}}]}}`+"\n")
	req := httptest.NewRequest(http.MethodPatch, ManagementPrefix+"settings", strings.NewReader(`{"routing": {"strategy": "fake-provider-secret"}}`))
	req.Header.Set("Authorization", "Bearer fake-management-key")
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	c.Management().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "pluxy-redacted-") || strings.Contains(rec.Body.String(), "fake-provider-secret") {
		t.Errorf("reply %d: %s", rec.Code, rec.Body.String())
	}
}

const leakyConfig = `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-management-key",
	"routing": {"strategy": "fake-provider-secret"},
	"extension": {"manifest": "missing.json", "accounts": [{"id": "a", "credential": {"kind": "api_key", "api_key": "fake-provider-secret"}}]}}` + "\n"

func TestFailedReloadLogsNoSecret(t *testing.T) {
	c, path := safeCore(t, safeConfig)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	if err := os.WriteFile(path, []byte(leakyConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	err := c.Reload("test")
	if err == nil || strings.Contains(err.Error(), "fake-provider-secret") || !strings.Contains(err.Error(), "pluxy-redacted-") {
		t.Fatalf("Reload = %v, want a refusal without the secret", err)
	}
	if !strings.Contains(buf.String(), "not applied") || strings.Contains(buf.String(), "fake-provider-secret") {
		t.Errorf("log: %s", buf.String())
	}
	if s := c.Status(); s.Desired.Error == "" || strings.Contains(s.Desired.Error, "fake-provider-secret") {
		t.Errorf("status desired.error = %q", s.Desired.Error)
	}
}

func TestFailedStartShowsNoSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(leakyConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err == nil || strings.Contains(err.Error(), "fake-provider-secret") || !strings.Contains(err.Error(), "pluxy-redacted-") {
		t.Fatalf("Start = %v, want a refusal without the secret", err)
	}
}

func TestScrubConfigError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(leakyConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := server.LoadConfig(path)
	if err == nil || !strings.Contains(err.Error(), "fake-provider-secret") {
		t.Fatalf("LoadConfig = %v, want a refusal that quotes the value", err)
	}
	if got := ScrubConfigError(path, err); strings.Contains(got.Error(), "fake-provider-secret") || !errors.Is(got, err) {
		t.Errorf("ScrubConfigError = %v", got)
	}
}

func TestAccountRedactorRefusesACopyWithItsLine(t *testing.T) {
	const key = "sk-real-secret-value-1234"
	r := accountRedactor{configdoc.NewRedactor()}
	cur := "{\n  \"api_key\": \"" + key + "\",\n  \"note\": \"" + key + "\"\n}\n"
	sent := "{\n  \"api_key\": \"brand-new-key-999999\",\n  \"note\": \"" + r.Placeholder(key) + "\"\n}\n"
	_, err := r.RestoreSettings([]byte(sent), []byte(cur))
	if !errors.Is(err, server.ErrSecretCopy) || !strings.HasPrefix(err.Error(), "settings: line 3: a redacted value is a copy of a secret") || strings.Contains(err.Error(), key) {
		t.Errorf("RestoreSettings = %v, want server.ErrSecretCopy naming line 3", err)
	}
}

func TestSettingsSaveListenForARestartAndKeepApplyingTheRest(t *testing.T) {
	h, path := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	get := func() management.Settings {
		t.Helper()
		rec := manageCall(t, h, http.MethodGet, "/settings", "")
		var s management.Settings
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
			t.Fatalf("GET /settings = %d %s", rec.Code, rec.Body)
		}
		return s
	}
	if s := get(); s.Listen != "127.0.0.1:0" || s.ListenAfterRestart != "" || s.ManagementAllowRemote || !s.FromThisComputer {
		t.Fatalf("settings at the start = %+v", s)
	}

	if rec := manageCall(t, h, http.MethodPatch, "/settings", `{"listen": "127.0.0.1:18417"}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH listen = %d %s", rec.Code, rec.Body)
	}
	if s := get(); s.Listen != "127.0.0.1:0" || s.ListenAfterRestart != "127.0.0.1:18417" {
		t.Errorf("after saving a listen address: listen %q, after restart %q", s.Listen, s.ListenAfterRestart)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"listen":"127.0.0.1:18417"`) {
		t.Errorf("the file does not hold the address:\n%s", b)
	}

	if rec := manageCall(t, h, http.MethodPatch, "/settings", `{"management_allow_remote": true}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH management_allow_remote with an address waiting = %d %s", rec.Code, rec.Body)
	}
	s := get()
	if !s.ManagementAllowRemote || s.Listen != "127.0.0.1:0" || s.ListenAfterRestart != "127.0.0.1:18417" {
		t.Errorf("settings = %+v", s)
	}
	var status management.Status
	if rec := manageCall(t, h, http.MethodGet, "/status", ""); json.Unmarshal(rec.Body.Bytes(), &status) != nil || status.Desired.Revision != status.Active.Revision || status.Desired.Error != "" {
		t.Errorf("status = %+v, want the newest file in use", status)
	}

	if rec := manageCall(t, h, http.MethodPatch, "/settings", `{"listen": "127.0.0.1:0"}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH the active address = %d %s", rec.Code, rec.Body)
	}
	if s := get(); s.ListenAfterRestart != "" {
		t.Errorf("after restart = %q, want none", s.ListenAfterRestart)
	}

	before, _ := os.ReadFile(path)
	for name, body := range map[string]string{
		"no port":                                `{"listen": "127.0.0.1"}`,
		"a port too large":                       `{"listen": "127.0.0.1:70000"}`,
		"an address this computer does not have": `{"listen": "192.0.2.77:8400"}`,
	} {
		if rec := manageCall(t, h, http.MethodPatch, "/settings", body); rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("a refused address changed the file:\n%s", after)
	}
}

func TestSettingsSayWhenTheCallIsFromAnotherComputer(t *testing.T) {
	h, _ := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","management_allow_remote":true}`)
	req := httptest.NewRequest(http.MethodGet, management.Prefix+"/settings", nil)
	req.RemoteAddr = "192.0.2.10:5555"
	req.Header.Set("Authorization", "Bearer mgmt-key")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var s management.Settings
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil || s.FromThisComputer || !s.ManagementAllowRemote {
		t.Errorf("GET /settings from another computer = %d %s", rec.Code, rec.Body)
	}
}

func TestConfigDocumentWithANewListenAddressSavesAndWaits(t *testing.T) {
	h, path := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	content := `{"listen":"127.0.0.1:18417","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","management_allow_remote":true}`
	body, _ := json.Marshal(map[string]string{"content": content})
	rec := manageCall(t, h, http.MethodPost, "/config/validate", string(body))
	var checked struct {
		Valid bool   `json:"valid"`
		Error string `json:"error"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &checked) != nil || !checked.Valid {
		t.Fatalf("validate = %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, h, http.MethodPut, "/config", string(body)); rec.Code != http.StatusOK {
		t.Fatalf("PUT /config = %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "127.0.0.1:18417") {
		t.Errorf("file = %s", b)
	}
	var s management.Settings
	rec = manageCall(t, h, http.MethodGet, "/settings", "")
	if json.Unmarshal(rec.Body.Bytes(), &s) != nil || s.Listen != "127.0.0.1:0" || s.ListenAfterRestart != "127.0.0.1:18417" || !s.ManagementAllowRemote {
		t.Errorf("settings = %+v", s)
	}
}

func TestTransientErrorCooldownRoundTrip(t *testing.T) {
	patchBody := func(v int64) string {
		t.Helper()
		b, err := json.Marshal(map[string]any{
			"routing": map[string]any{
				"transient_error_cooldown_ms": v,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	readCooldown := func(t *testing.T, h http.Handler) int64 {
		t.Helper()
		rec := manageCall(t, h, http.MethodGet, "/settings", "")
		var s management.Settings
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
			t.Fatalf("GET /settings = %d %s", rec.Code, rec.Body)
		}
		return s.Routing.TransientErrorCooldownMS
	}

	t.Run("patch and read round trip", func(t *testing.T) {
		h, _ := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
		for _, tc := range []struct {
			name string
			want int64
		}{
			{"disabled", -1},
			{"core backoff", 0},
			{"milliseconds", 20000},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := manageCall(t, h, http.MethodPatch, "/settings", patchBody(tc.want))
				var reply management.Settings
				if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
					t.Fatalf("PATCH /settings = %d %s", rec.Code, rec.Body)
				}
				if got := reply.Routing.TransientErrorCooldownMS; got != tc.want {
					t.Errorf("PATCH reply transient_error_cooldown_ms = %v, want %v", got, tc.want)
				}
				first := readCooldown(t, h)
				if first != tc.want {
					t.Errorf("GET /settings transient_error_cooldown_ms = %v, want %v", first, tc.want)
				}
				rec = manageCall(t, h, http.MethodPatch, "/settings", patchBody(first))
				if rec.Code != http.StatusOK {
					t.Fatalf("write-back PATCH /settings (%v) = %d %s", first, rec.Code, rec.Body)
				}
				if second := readCooldown(t, h); second != tc.want {
					t.Errorf("GET /settings after write-back = %v, want %v", second, tc.want)
				}
			})
		}
	})

	t.Run("any negative ms reads as -1 and round trips", func(t *testing.T) {
		for _, raw := range []string{"-1", "-500", "-5000"} {
			t.Run(raw+"ms", func(t *testing.T) {
				h, _ := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","routing":{"transient_error_cooldown_ms":`+raw+`}}`)
				got := readCooldown(t, h)
				if got != -1 {
					t.Errorf("GET /settings for %sms = %v, want -1", raw, got)
				}
				rec := manageCall(t, h, http.MethodPatch, "/settings", patchBody(got))
				if rec.Code != http.StatusOK {
					t.Fatalf("write-back PATCH /settings (%v) = %d %s", got, rec.Code, rec.Body)
				}
				if after := readCooldown(t, h); after != -1 {
					t.Errorf("GET /settings after write-back = %v, want -1", after)
				}
			})
		}
	})
}

func TestNonstreamKeepaliveSetting(t *testing.T) {
	h, _ := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	if got := getSettings(t, h).Routing.NonstreamKeepaliveMS; got != 15000 {
		t.Errorf("nonstream_keepalive_ms of a config that does not set it = %d, want 15000", got)
	}
	for _, want := range []int64{0, 2500} {
		rec := manageCall(t, h, http.MethodPatch, "/settings", fmt.Sprintf(`{"routing":{"nonstream_keepalive_ms":%d}}`, want))
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
		}
		if got := getSettings(t, h).Routing.NonstreamKeepaliveMS; got != want {
			t.Errorf("nonstream_keepalive_ms = %d, want %d", got, want)
		}
	}
	if rec := manageCall(t, h, http.MethodPatch, "/settings", `{"routing":{"nonstream_keepalive_ms":-1}}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a negative interval = %d %s", rec.Code, rec.Body)
	}
}

func TestProviderPauseSettings(t *testing.T) {
	h, path := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	if r := getSettings(t, h).Routing; r.PauseProviderAfter != 5 || r.MaxProviderAttempts != 3 {
		t.Errorf("defaults: pause_provider_after %d, max_provider_attempts %d, want 5 and 3", r.PauseProviderAfter, r.MaxProviderAttempts)
	}
	rec := manageCall(t, h, http.MethodPatch, "/settings", `{"routing":{"pause_provider_after":0,"max_provider_attempts":7}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	if r := getSettings(t, h).Routing; r.PauseProviderAfter != 0 || r.MaxProviderAttempts != 7 {
		t.Errorf("after PATCH: pause_provider_after %d, max_provider_attempts %d, want 0 and 7", r.PauseProviderAfter, r.MaxProviderAttempts)
	}
	file, _ := os.ReadFile(path)
	var cfg struct {
		Routing route.Config `json:"routing"`
	}
	if err := json.Unmarshal(file, &cfg); err != nil || cfg.Routing.PauseAfter() != 0 || cfg.Routing.ProviderAttempts() != 7 {
		t.Errorf("file routing = %+v (%v), want pause_provider_after 0 and max_provider_attempts 7:\n%s", cfg.Routing, err, file)
	}
	for _, body := range []string{`{"routing":{"pause_provider_after":-1}}`, `{"routing":{"max_provider_attempts":1.5}}`} {
		if rec := manageCall(t, h, http.MethodPatch, "/settings", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", body, rec.Code, rec.Body)
		}
	}
}

func TestManageSettingsExtendedJSONAndYAML(t *testing.T) {
	getSettings := func(t *testing.T, h http.Handler) management.Settings {
		t.Helper()
		rec := manageCall(t, h, http.MethodGet, "/settings", "")
		var s management.Settings
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
			t.Fatalf("GET /settings = %d %s", rec.Code, rec.Body)
		}
		return s
	}

	t.Run("json", func(t *testing.T) {
		h, path := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
		s := getSettings(t, h)
		if !s.Models.CatalogueRefresh || s.Packages.UpdateCheck || s.Packages.AutoUpdate || s.Usage.KeepDays != 90 || s.TrustedProxies == nil || len(s.TrustedProxies) != 0 || s.Extensions == nil || len(s.Extensions) != 0 {
			t.Fatalf("defaults = %+v", s)
		}

		patch := `{
			"models": {"catalogue_refresh": false},
			"packages": {"update_check": true, "auto_update": true},
			"usage": {"keep_days": 30},
			"trusted_proxies": ["127.0.0.1", "10.0.0.0/8"],
			"extensions": {"pluxy/claude": {"model_alias": [{"name": "claude-sonnet-4-5", "alias": "sonnet", "fork": true}], "excluded_models": ["claude-3-*"]}}
		}`
		rec := manageCall(t, h, http.MethodPatch, "/settings", patch)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
		}
		s = getSettings(t, h)
		if s.Models.CatalogueRefresh || !s.Packages.UpdateCheck || !s.Packages.AutoUpdate || s.Usage.KeepDays != 30 {
			t.Fatalf("after PATCH = %+v", s)
		}
		if len(s.TrustedProxies) != 2 || s.TrustedProxies[0] != "127.0.0.1" || s.TrustedProxies[1] != "10.0.0.0/8" {
			t.Fatalf("trusted-proxies = %q", s.TrustedProxies)
		}
		rule, ok := s.Extensions["pluxy/claude"]
		if !ok || len(rule.ModelAlias) != 1 || rule.ModelAlias[0].Alias != "sonnet" || !rule.ModelAlias[0].Fork || len(rule.ExcludedModels) != 1 || rule.ExcludedModels[0] != "claude-3-*" {
			t.Fatalf("extensions = %+v", s.Extensions)
		}

		rec = manageCall(t, h, http.MethodPatch, "/settings", `{"trusted_proxies": [], "extensions": {"pluxy/claude": null}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("clear PATCH = %d %s", rec.Code, rec.Body)
		}
		s = getSettings(t, h)
		if len(s.TrustedProxies) != 0 || len(s.Extensions) != 0 {
			t.Fatalf("after clear = proxies:%q extensions:%+v", s.TrustedProxies, s.Extensions)
		}

		before, _ := os.ReadFile(path)
		for name, body := range map[string]string{
			"bad proxy":          `{"trusted_proxies": ["nope"]}`,
			"negative keep_days": `{"usage": {"keep_days": -1}}`,
			"bad model alias":    `{"extensions": {"pluxy/claude": {"model_alias": [{"name": "a"}]}}}`,
			"bad extension id":   `{"extensions": {"claude": {"excluded_models": ["a"]}}}`,
		} {
			rec := manageCall(t, h, http.MethodPatch, "/settings", body)
			if rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" {
				t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
			}
		}
		if after, _ := os.ReadFile(path); string(after) != string(before) {
			t.Errorf("refused PATCH changed file:\n%s", after)
		}
	})

	t.Run("yaml", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.yaml")
		initial := "server:\n  host: 127.0.0.1\n  port: 0\naccess:\n  api-keys:\n    - fake-client-key-1\nmanagement:\n  secret-key: mgmt-key\n"
		if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Start(Options{ConfigPath: path, SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Stop)
		h := c.Management()

		rec := manageCall(t, h, http.MethodPatch, "/settings", `{"packages": {"update_check": true, "auto_update": true}, "trusted_proxies": ["127.0.0.1", "10.0.0.0/8"]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("yaml PATCH supported keys = %d %s", rec.Code, rec.Body)
		}
		s := getSettings(t, h)
		if !s.Packages.UpdateCheck || !s.Packages.AutoUpdate || len(s.TrustedProxies) != 2 {
			t.Fatalf("yaml GET = %+v", s)
		}

		before, _ := os.ReadFile(path)
		for name, body := range map[string]string{
			"models.catalogue_refresh":      `{"models": {"catalogue_refresh": false}}`,
			"usage.keep_days":               `{"usage": {"keep_days": 30}}`,
			"extensions":                    `{"extensions": {"pluxy/claude": {"excluded_models": ["a"]}}}`,
			"routing.pause_provider_after":  `{"routing": {"pause_provider_after": 2}}`,
			"routing.max_provider_attempts": `{"routing": {"max_provider_attempts": 2}}`,
		} {
			rec := manageCall(t, h, http.MethodPatch, "/settings", body)
			if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" {
				t.Errorf("yaml %s: %d %s, want 409 conflict", name, rec.Code, rec.Body)
			}
		}
		if after, _ := os.ReadFile(path); string(after) != string(before) {
			t.Errorf("yaml 409 changed file:\n%s", after)
		}
	})
}

func writeSelfSignedPair(t *testing.T, certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "pluxy-test"},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		t.Fatal(err)
	}
}

func getSettings(t *testing.T, h http.Handler) management.Settings {
	t.Helper()
	rec := manageCall(t, h, http.MethodGet, "/settings", "")
	var s management.Settings
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
		t.Fatalf("GET /settings = %d %s", rec.Code, rec.Body)
	}
	return s
}

func TestSettingsSaveTLSForARestartAndValidatePair(t *testing.T) {
	h, path := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	dir := filepath.Dir(path)
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	writeSelfSignedPair(t, certPath, keyPath)
	otherCert, otherKey := filepath.Join(dir, "other-cert.pem"), filepath.Join(dir, "other-key.pem")
	writeSelfSignedPair(t, otherCert, otherKey)

	if s := getSettings(t, h); s.TLS.Enable || s.TLS.Cert != "" || s.TLS.Key != "" || s.TLSAfterRestart != nil {
		t.Fatalf("settings at the start = %+v", s)
	}

	before, _ := os.ReadFile(path)
	for name, body := range map[string]string{
		"missing cert and key": `{"tls": {"enable": true}}`,
		"missing files":        `{"tls": {"enable": true, "cert": "missing.pem", "key": "missing.key"}}`,
		"mismatched pair":      `{"tls": {"enable": true, "cert": "cert.pem", "key": "other-key.pem"}}`,
	} {
		rec := manageCall(t, h, http.MethodPatch, "/settings", body)
		if rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" {
			t.Errorf("%s: %d %s, want 400 invalid_request", name, rec.Code, rec.Body)
		}
		if name != "missing cert and key" && !strings.Contains(rec.Body.String(), ".pem") {
			t.Errorf("%s: error does not name the file: %s", name, rec.Body)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("a refused tls change wrote the file:\n%s", after)
	}

	rec := manageCall(t, h, http.MethodPatch, "/settings", `{"tls": {"enable": true, "cert": "cert.pem", "key": "key.pem"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH tls enable = %d %s", rec.Code, rec.Body)
	}
	s := getSettings(t, h)
	if s.TLS.Enable || s.TLSAfterRestart == nil || !s.TLSAfterRestart.Enable || s.TLSAfterRestart.Cert != certPath || s.TLSAfterRestart.Key != keyPath {
		t.Errorf("after saving tls: running %+v, after restart %+v", s.TLS, s.TLSAfterRestart)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"cert":"cert.pem"`) {
		t.Errorf("the file does not hold the tls config:\n%s", b)
	}

	rec = manageCall(t, h, http.MethodPatch, "/settings", `{"management_allow_remote": true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH another setting with tls waiting = %d %s", rec.Code, rec.Body)
	}
	if s := getSettings(t, h); !s.ManagementAllowRemote || s.TLS.Enable || s.TLSAfterRestart == nil || !s.TLSAfterRestart.Enable {
		t.Errorf("settings after another patch = %+v", s)
	}

	rec = manageCall(t, h, http.MethodPatch, "/settings", `{"tls": {"enable": false}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH tls disable = %d %s", rec.Code, rec.Body)
	}
	if s := getSettings(t, h); s.TLS.Enable || s.TLSAfterRestart != nil {
		t.Errorf("after turning tls back off: running %+v, after restart %+v", s.TLS, s.TLSAfterRestart)
	}

	t.Run("yaml", func(t *testing.T) {
		yamlDir := t.TempDir()
		yamlPath := filepath.Join(yamlDir, "config.yaml")
		writeSelfSignedPair(t, filepath.Join(yamlDir, "cert.pem"), filepath.Join(yamlDir, "key.pem"))
		src := "server:\n  host: 127.0.0.1\n  port: 0\naccess:\n  api-keys: [fake-client-key-1]\nmanagement:\n  secret-key: mgmt-key\n"
		if err := os.WriteFile(yamlPath, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Start(Options{ConfigPath: yamlPath, SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Stop)
		yh := c.Management()

		rec := manageCall(t, yh, http.MethodPatch, "/settings", `{"tls": {"enable": true, "cert": "cert.pem", "key": "key.pem"}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("yaml PATCH tls = %d %s", rec.Code, rec.Body)
		}
		ys := getSettings(t, yh)
		if ys.TLS.Enable || ys.TLSAfterRestart == nil || !ys.TLSAfterRestart.Enable || ys.TLSAfterRestart.Cert != filepath.Join(yamlDir, "cert.pem") {
			t.Errorf("yaml settings = %+v", ys)
		}
	})
}

func TestConfigTLSValidationAndReload(t *testing.T) {
	h, path := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	dir := filepath.Dir(path)
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	writeSelfSignedPair(t, certPath, keyPath)
	otherCert, otherKey := filepath.Join(dir, "other-cert.pem"), filepath.Join(dir, "other-key.pem")
	writeSelfSignedPair(t, otherCert, otherKey)

	badDoc := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","tls":{"enable":true,"cert":"missing.pem","key":"missing.key"}}`
	mismatchDoc := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","tls":{"enable":true,"cert":"cert.pem","key":"other-key.pem"}}`
	goodDoc := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","tls":{"enable":true,"cert":"cert.pem","key":"key.pem"}}`

	before, _ := os.ReadFile(path)
	for name, doc := range map[string]string{"missing files": badDoc, "mismatched pair": mismatchDoc} {
		payload, _ := json.Marshal(map[string]string{"content": doc})
		rec := manageCall(t, h, http.MethodPost, "/config/validate", string(payload))
		var val struct {
			Valid bool   `json:"valid"`
			Error string `json:"error"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &val) != nil || val.Valid || !strings.Contains(val.Error, ".pem") {
			t.Errorf("%s validate: %d %s", name, rec.Code, rec.Body)
		}
		rec = manageCall(t, h, http.MethodPut, "/config", string(payload))
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), ".pem") {
			t.Errorf("%s PUT /config: %d %s, want 422", name, rec.Code, rec.Body)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("refused PUT /config wrote the file:\n%s", after)
	}

	goodPayload, _ := json.Marshal(map[string]string{"content": goodDoc})
	rec := manageCall(t, h, http.MethodPost, "/config/validate", string(goodPayload))
	var val struct {
		Valid   bool     `json:"valid"`
		Notices []string `json:"notices"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &val) != nil || !val.Valid || !slices.ContainsFunc(val.Notices, func(s string) bool { return strings.Contains(s, "tls") }) {
		t.Fatalf("good validate: %d %s", rec.Code, rec.Body)
	}

	if err := os.WriteFile(path, []byte(badDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = manageCall(t, h, http.MethodPost, "/reload", "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reload bad tls = %d %s, want 422", rec.Code, rec.Body)
	}
	rec = manageCall(t, h, http.MethodGet, "/status", "")
	var st struct {
		Desired struct {
			Error string `json:"error"`
		} `json:"desired"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &st) != nil || !strings.Contains(st.Desired.Error, "missing.pem") {
		t.Fatalf("status after bad hand-edited tls: %d %s", rec.Code, rec.Body)
	}
	if s := getSettings(t, h); s.TLS.Enable || s.TLSAfterRestart != nil {
		t.Errorf("settings after bad reload = %+v", s)
	}

	rec = manageCall(t, h, http.MethodPut, "/config", string(goodPayload))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /config good tls = %d %s", rec.Code, rec.Body)
	}
	if s := getSettings(t, h); s.TLS.Enable || s.TLSAfterRestart == nil || !s.TLSAfterRestart.Enable || s.TLSAfterRestart.Cert != certPath || s.TLSAfterRestart.Key != keyPath {
		t.Errorf("settings after PUT good tls: running %+v, after restart %+v", s.TLS, s.TLSAfterRestart)
	}
}

func TestSettingsBaseHash(t *testing.T) {
	type settingsReply struct {
		management.Settings
		Hash string `json:"hash"`
	}
	readSettings := func(t *testing.T, h http.Handler) settingsReply {
		t.Helper()
		rec := manageCall(t, h, http.MethodGet, "/settings", "")
		var s settingsReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
			t.Fatalf("GET /settings = %d %s", rec.Code, rec.Body)
		}
		return s
	}
	activeRev := func(t *testing.T, h http.Handler) uint64 {
		t.Helper()
		rec := manageCall(t, h, http.MethodGet, "/status", "")
		var st management.Status
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &st) != nil {
			t.Fatalf("GET /status = %d %s", rec.Code, rec.Body)
		}
		return st.Active.Revision
	}
	diskHash := func(t *testing.T, path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return fileHash(b)
	}

	const initial = `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`

	t.Run("get returns file hash", func(t *testing.T) {
		h, path := startManagementCore(t, initial)
		s := readSettings(t, h)
		if want := diskHash(t, path); s.Hash != want {
			t.Fatalf("GET /settings hash = %q, want %q", s.Hash, want)
		}
	})

	t.Run("a stale manifest ID cannot redirect model rules to another extension", func(t *testing.T) {
		setTestHome(t)
		c := startRulesCore(t).core
		path := c.opts.ConfigPath
		writeTestFile(t, path, `{"extension":{"manifest":"replacement.json"}}`)
		before := diskHash(t, path)
		rec := manageCall(t, c.Management(), http.MethodPatch, "/settings", `{"extensions":{"coretest/echo":{"excluded_models":["m"]}}}`)
		if rec.Code != http.StatusConflict || diskHash(t, path) != before {
			t.Fatalf("PATCH with a replaced manifest: %d %s", rec.Code, rec.Body)
		}
	})

	for name, rules := range map[string]string{
		"alias":                    `"acme/router":{"model_alias":[{"name":"m","alias":"new"}]}`,
		"reset":                    `"acme/router":null`,
		"package becomes manifest": `"acme/other":{"excluded_models":["new"]}`,
	} {
		t.Run("replacing a manifest in place/"+name, func(t *testing.T) {
			setTestHome(t)
			manifest := filepath.Join(askingFolder(t), "pluxy-extension.json")
			cfg := strings.TrimSuffix(initial, "}") + fmt.Sprintf(`,"extension":{"manifest":%q,"excluded_models":["original"]}}`, manifest)
			c, path := startCoreWith(t, cfg)
			h := c.Management()
			before := readSettings(t, h)
			revision := activeRev(t, h)
			if c.Config().Extension.ID != "acme/router" || before.Hash != diskHash(t, path) {
				t.Fatal("initial manifest or hash missing")
			}
			raw, err := os.ReadFile(manifest)
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, manifest, strings.Replace(string(raw), "acme/router", "acme/other", 1))
			patch := func(rules string) *httptest.ResponseRecorder {
				return manageCall(t, h, http.MethodPatch, "/settings", fmt.Sprintf(`{"base_hash":%q,"extensions":{%s}}`, before.Hash, rules))
			}
			if rec := patch(rules); rec.Code != http.StatusConflict || activeRev(t, h) != revision || diskHash(t, path) != before.Hash {
				t.Fatalf("PATCH %s returned %d with manifest %q, want a conflict with the original revision and file", rules, rec.Code, c.Config().Extension.ID)
			}
			if err := c.Reload("load replacement manifest"); err != nil {
				t.Fatal(err)
			}
			if rec := patch(`"acme/other":{"excluded_models":["new"]}`); rec.Code != http.StatusOK || c.Config().Extension.ID != "acme/other" || !slices.Equal(c.Config().Extension.ExcludedModels, []string{"new"}) {
				t.Fatalf("PATCH after reload: %d %s", rec.Code, rec.Body)
			}
		})
	}

	t.Run("patch with matching base_hash saves and returns new hash", func(t *testing.T) {
		h, path := startManagementCore(t, initial)
		before := readSettings(t, h)
		body, _ := json.Marshal(map[string]any{
			"base_hash":               before.Hash,
			"management_allow_remote": true,
		})
		rec := manageCall(t, h, http.MethodPatch, "/settings", string(body))
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH with matching base_hash = %d %s", rec.Code, rec.Body)
		}
		var reply settingsReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("decode PATCH reply: %v", err)
		}
		want := diskHash(t, path)
		if !reply.ManagementAllowRemote || reply.Hash != want || reply.Hash == before.Hash {
			t.Fatalf("PATCH reply = %+v, want allow_remote=true and hash %q (was %q)", reply, want, before.Hash)
		}
	})

	t.Run("patch with stale base_hash conflicts without changing file or revision", func(t *testing.T) {
		h, path := startManagementCore(t, initial)
		stale := readSettings(t, h).Hash
		if rec := manageCall(t, h, http.MethodPatch, "/settings", `{"management_allow_remote": true}`); rec.Code != http.StatusOK {
			t.Fatalf("intervening PATCH = %d %s", rec.Code, rec.Body)
		}
		beforeBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		revBefore := activeRev(t, h)

		body, _ := json.Marshal(map[string]any{
			"base_hash":            stale,
			"token_count_estimate": false,
		})
		rec := manageCall(t, h, http.MethodPatch, "/settings", string(body))
		if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), "the config file changed since these settings were read; read them again") {
			t.Fatalf("stale PATCH = %d %s, want 409 conflict", rec.Code, rec.Body)
		}
		afterBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(afterBytes, beforeBytes) {
			t.Errorf("stale PATCH changed file:\n%s", afterBytes)
		}
		if revAfter := activeRev(t, h); revAfter != revBefore {
			t.Errorf("active revision = %d, want %d", revAfter, revBefore)
		}
	})

	t.Run("unapplied disk edit keeps snapshot hash and conflicts on patch", func(t *testing.T) {
		for name, diskContent := range map[string]string{
			"unapplied valid edit": `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","management_allow_remote":true}`,
			"unparseable edit":     `{not json`,
		} {
			t.Run(name, func(t *testing.T) {
				h, path := startManagementCore(t, initial)
				snapHash := readSettings(t, h).Hash
				revBefore := activeRev(t, h)

				if err := os.WriteFile(path, []byte(diskContent), 0o600); err != nil {
					t.Fatal(err)
				}
				if got := readSettings(t, h).Hash; got != snapHash {
					t.Fatalf("GET /settings hash after disk edit = %q, want active snapshot hash %q", got, snapHash)
				}

				body, _ := json.Marshal(map[string]any{
					"base_hash":            snapHash,
					"token_count_estimate": false,
				})
				rec := manageCall(t, h, http.MethodPatch, "/settings", string(body))
				if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), "has not loaded yet") {
					t.Fatalf("PATCH after disk edit = %d %s, want 409 conflict saying the change is not loaded yet", rec.Code, rec.Body)
				}
				afterBytes, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if string(afterBytes) != diskContent {
					t.Errorf("conflicting PATCH changed file:\n%s", afterBytes)
				}
				if revAfter := activeRev(t, h); revAfter != revBefore {
					t.Errorf("active revision = %d, want %d", revAfter, revBefore)
				}
			})
		}
	})

	t.Run("a disk edit that failed to load is named in the conflict", func(t *testing.T) {
		h, path := startManagementCore(t, initial)
		snapHash := readSettings(t, h).Hash
		if err := os.WriteFile(path, []byte(`{not json`), 0o600); err != nil {
			t.Fatal(err)
		}
		if rec := manageCall(t, h, http.MethodPost, "/reload", ""); rec.Code < 400 {
			t.Fatalf("POST /reload of a broken file = %d %s, want a refusal", rec.Code, rec.Body)
		}
		body, _ := json.Marshal(map[string]any{"base_hash": snapHash, "token_count_estimate": false})
		rec := manageCall(t, h, http.MethodPatch, "/settings", string(body))
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "a change pluxy could not load") || !strings.Contains(rec.Body.String(), "invalid character") {
			t.Fatalf("PATCH after a failed load = %d %s, want 409 naming the load error", rec.Code, rec.Body)
		}
		if b, _ := os.ReadFile(path); string(b) != `{not json` {
			t.Errorf("conflicting PATCH changed file:\n%s", b)
		}
	})

	t.Run("patch without base_hash behaves as before", func(t *testing.T) {
		h, path := startManagementCore(t, initial)
		rec := manageCall(t, h, http.MethodPatch, "/settings", `{"management_allow_remote": true}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH without base_hash = %d %s", rec.Code, rec.Body)
		}
		var reply settingsReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("decode PATCH reply: %v", err)
		}
		if want := diskHash(t, path); !reply.ManagementAllowRemote || reply.Hash != want {
			t.Fatalf("PATCH reply = %+v, want allow_remote=true and hash %q", reply, want)
		}
	})

	t.Run("non-string base_hash is 400", func(t *testing.T) {
		h, _ := startManagementCore(t, initial)
		for name, body := range map[string]string{
			"number": `{"base_hash": 123}`,
			"bool":   `{"base_hash": true}`,
			"object": `{"base_hash": {}}`,
			"array":  `{"base_hash": []}`,
		} {
			rec := manageCall(t, h, http.MethodPatch, "/settings", body)
			if rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" || strings.Contains(rec.Body.String(), "unknown field") {
				t.Errorf("base_hash %s: %d %s, want 400 invalid_request type error", name, rec.Code, rec.Body)
			}
		}
	})
}

func TestSettingsNameAValueOfTheWrongKindInPlainWords(t *testing.T) {
	h, _ := startManagementCore(t, managementTestConfig)
	for body, want := range map[string]string{
		`{"routing":{"nonstream_keepalive_ms":1.5}}`:     "routing.nonstream_keepalive_ms takes a whole number of milliseconds, not 1.5",
		`{"routing":{"request_retry":"3"}}`:              `routing.request_retry takes a whole number, not "3"`,
		`{"routing":{"session_affinity":{"enabled":1}}}`: "routing.session_affinity.enabled takes true or false, not 1",
		`{"routing":{"max_wait":5}}`:                     `there is no setting "routing.max_wait": did you mean routing.max_wait_ms? (pluxy settings list shows every setting)`,
		`{"routing":{"retry":{"max-retry-interval":5}}}`: `there is no setting "routing.retry.max-retry-interval": it is now routing.max_wait_ms, in milliseconds (pluxy settings list shows every setting)`,
		`{"base_hash":[]}`:                               "base_hash takes the hash GET /settings shows",
	} {
		rec := manageCall(t, h, http.MethodPatch, "/settings", body)
		var got management.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusBadRequest || got.Error.Code != "invalid_request" || got.Error.Message != want {
			t.Errorf("%s: %d %+v, want 400 invalid_request %q", body, rec.Code, got.Error, want)
		}
	}
}

func TestStatusIncludesConfigNotices(t *testing.T) {
	weak, _ := safeCore(t, `{"listen": "127.0.0.1:0", "client_keys": ["short-key"], "management_key": "fake-management-key"}`+"\n")
	if got := weak.Status().Notices; len(got) != 1 || !strings.Contains(got[0], "client_keys entry 1") || !strings.Contains(got[0], "shorter than 16") {
		t.Errorf("weak status notices = %q, want one short-key notice", got)
	}
	good, _ := safeCore(t, safeConfig)
	s := good.Status()
	if len(s.Notices) != 0 {
		t.Errorf("good status notices = %q, want none", s.Notices)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"notices"`) {
		t.Errorf("status JSON %s should omit empty notices", b)
	}
}

func waitForNotice(t *testing.T, c *Core, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, n := range c.Status().Notices {
			if strings.Contains(n, want) {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("status notices = %q, never held %q", c.Status().Notices, want)
}

func TestCoreWarnsOfAClientKeyThatIsTheHashedManagementKey(t *testing.T) {
	hash, err := cheapHash("fake-shared-key-000001")
	if err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf(`{"listen":"127.0.0.1:0","client_keys":["fake-client-key-00001","fake-shared-key-000001"],"management_key":%q}`, hash)
	const want = "client_keys entry 2 is the same as management_key"
	loaded, _ := safeCore(t, content+"\n")
	waitForNotice(t, loaded, want)
	if got := loaded.Status().Notices; len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("status notices = %q, want one %q", got, want)
	}
	if err := loaded.WriteConfig("test", func(cur []byte) ([]byte, error) { return append(cur, ' '), nil }); err != nil {
		t.Fatal(err)
	}
	if got := loaded.Status().Notices; len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("status notices right after a reload = %q, want one %q", got, want)
	}
	h, _ := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	body, _ := json.Marshal(map[string]string{"content": content})
	rec := manageCall(t, h, http.MethodPost, "/config/validate", string(body))
	var checked struct {
		Valid   bool     `json:"valid"`
		Notices []string `json:"notices"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &checked) != nil || !checked.Valid || len(checked.Notices) != 1 || !strings.Contains(checked.Notices[0], want) {
		t.Errorf("validate = %d %s, want one %q", rec.Code, rec.Body, want)
	}
}

func TestSettingsSchemaDescribesEverySettingShown(t *testing.T) {
	h, _ := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	rec := manageCall(t, h, http.MethodGet, "/settings/schema", "")
	var schema management.SettingsSchema
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &schema) != nil || len(schema.Settings) == 0 {
		t.Fatalf("GET /settings/schema = %d %s", rec.Code, rec.Body)
	}
	rec = manageCall(t, h, http.MethodGet, "/settings", "")
	var shown map[string]any
	if json.Unmarshal(rec.Body.Bytes(), &shown) != nil {
		t.Fatalf("GET /settings = %s", rec.Body)
	}
	byName := map[string]management.Setting{}
	for _, s := range schema.Settings {
		if s.About == "" || s.Type == "" {
			t.Errorf("%s has no type or description", s.Name)
		}
		byName[s.Name] = s
	}
	meta := []string{"hash", "from_this_computer", "listen_after_restart", "tls_after_restart"}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		if s, ok := byName[prefix]; ok {
			if prefix != "listen" && string(s.Default) != jsonOf(t, v) {
				t.Errorf("%s: an empty config shows %s, the schema's default is %s", prefix, jsonOf(t, v), s.Default)
			}
			delete(byName, prefix)
			return
		}
		m, ok := v.(map[string]any)
		if !ok {
			t.Errorf("GET /settings shows %s, which the schema does not list", prefix)
			return
		}
		for k, inner := range m {
			if prefix == "" && slices.Contains(meta, k) {
				continue
			}
			if prefix == "extensions" {
				continue
			}
			walk(strings.TrimPrefix(prefix+"."+k, "."), inner)
		}
	}
	walk("", shown)
	for name := range byName {
		if !strings.HasPrefix(name, "routing.timeouts.") && !strings.HasPrefix(name, "extensions.") && name != "payload" {
			t.Errorf("the schema lists %s, which GET /settings does not show", name)
		}
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSettingsSchemaFlagsRestartOnlyWhereAChangeWaitsForOne(t *testing.T) {
	h, _ := startManagementCore(t, managementTestConfig)
	rec := manageCall(t, h, http.MethodGet, "/settings/schema", "")
	var reply struct {
		Settings []management.Setting `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
	}
	restart := map[string]bool{}
	for _, s := range reply.Settings {
		restart[s.Name] = s.Restart
	}
	if restart["listen"] {
		t.Error("listen is flagged restart, but a new address is used at once")
	}
	for _, name := range []string{"tls.enable", "tls.cert", "tls.key"} {
		if !restart[name] {
			t.Errorf("%s is not flagged restart, but a change waits for one", name)
		}
	}
}
