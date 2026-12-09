package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

const (
	settingsPackage = "test/settings"
	settingsPhrase  = "sk-package-phrase-24680"
	settingsKey     = "sk-package-key-13579"
)

func settingsArchive(t *testing.T, version string) []byte {
	t.Helper()
	prog, err := os.ReadFile(filepath.Join(binDir, testenv.Exe("testext")))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := json.Marshal(map[string]any{
		"manifest_version": 0, "id": settingsPackage, "version": version, "protocol": []int{0},
		"programs": map[string]string{platform: testenv.Exe("testext")},
		"config": map[string]any{"version": 0, "schema": map[string]any{"type": "object", "properties": map[string]any{
			"greeting":        map[string]any{"type": "string", "default": "hello"},
			"unlock_phrase":   map[string]any{"type": "string", "writeOnly": true},
			"service_api_key": map[string]any{"type": "string"},
			"close_attach":    map[string]any{"type": "string"},
			"patch_url":       map[string]any{"type": "string"},
			"patch_key":       map[string]any{"type": "string", "writeOnly": true},
			"patch_version":   map[string]any{"type": "string"},
			"patch_greeting":  map[string]any{"type": "string"},
		}}},
	})
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.NoCompression)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		mode int64
		body []byte
	}{{"pluxy-extension.json", 0o644, m}, {testenv.Exe("testext"), 0o755, prog}, {"serve-attach", 0o644, nil}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func settingsRegistry(t *testing.T, versions ...string) string {
	t.Helper()
	dir := t.TempDir()
	var releases []any
	for _, v := range versions {
		archive := settingsArchive(t, v)
		name := "settings-" + v + ".tar.gz"
		if err := os.WriteFile(filepath.Join(dir, name), archive, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(archive)
		releases = append(releases, map[string]any{"version": v, "protocol": []int{0},
			"artifacts": map[string]any{platform: map[string]any{"url": name, "sha256": hex.EncodeToString(sum[:]), "size": len(archive)}}})
	}
	index, _ := json.Marshal(map[string]any{"registry_version": 0, "packages": map[string]any{settingsPackage: map[string]any{"releases": releases}}})
	path := filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, index, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func settingsStatus(s coreStatus) extensionStatus {
	for _, e := range s.Extensions {
		if e.ID == settingsPackage && e.State != "stopped" {
			return e
		}
	}
	return extensionStatus{}
}

func echoedSettings(t *testing.T, base string) string {
	t.Helper()
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(askOK(t, base, "settings-echo")), &reply); err != nil || len(reply.Choices) != 1 {
		t.Fatalf("settings-echo reply: %v %+v", err, reply)
	}
	return strings.TrimSuffix(reply.Choices[0].Message.Content, " done")
}

func waitEcho(t *testing.T, base, want string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := echoedSettings(t, base)
		if strings.Contains(got, want) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("the program's settings are %s; want them to hold %s", got, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func patchSettings(t *testing.T, base string, values map[string]any) {
	t.Helper()
	var reply struct {
		Values map[string]any `json:"values"`
		Set    []string       `json:"set"`
	}
	if code := manage(t, base, "PATCH", "/extensions/"+settingsPackage+"/config", map[string]any{"values": values}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH settings %v: status %d %+v", values, code, reply)
	}
}

func settingsCore(t *testing.T, idleStopMs int, versions ...string) (string, []string, *coreLog) {
	t.Helper()
	pkgDir := filepath.Join(t.TempDir(), "packages")
	cfg := map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(filepath.Dir(pkgDir), "credentials"),
		"packages":        map[string]any{"dir": pkgDir, "registries": []any{map[string]any{"name": "test", "url": settingsRegistry(t, versions...)}}},
		"extensions": map[string]any{settingsPackage: map[string]any{
			"accounts":     []any{map[string]any{"id": "settings-1", "models": []string{"settings-echo"}}},
			"idle_stop_ms": idleStopMs,
			"restart":      map[string]any{"backoff_ms": 50, "max_backoff_ms": 100, "quarantine_after": 3, "stable_ms": 60000},
		}},
	}
	base, _, logs := runCoreArgs(t, cfg, noWatch...)
	return base, []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}, logs
}

func TestAttachedPackageGetsItsSettingsWithoutARestart(t *testing.T) {
	base, env, logs := settingsCore(t, 60000, "0.1.0")
	if r := runCLIAgreeing(t, env, "ext", "install", settingsPackage); r.code != 0 {
		t.Fatalf("ext install: %s", r)
	}
	first := waitStatus(t, base, "the package running", func(s coreStatus) bool { return settingsStatus(s).State == "active" })
	pid := settingsStatus(first).PID
	if got := echoedSettings(t, base); got != `{"greeting":"hello"}` {
		t.Fatalf("settings at the start: %s; want the schema's default", got)
	}

	patchSettings(t, base, map[string]any{"greeting": "bonjour", "unlock_phrase": settingsPhrase})
	var changed map[string]any
	if code := manage(t, base, "PATCH", "/extensions/"+settingsPackage+"/config", map[string]any{"values": map[string]any{"service_api_key": settingsKey}}, &changed); code != http.StatusOK {
		t.Fatalf("PATCH of a secret-named setting: status %d %v", code, changed)
	}
	var read map[string]any
	if code := manage(t, base, "GET", "/extensions/"+settingsPackage+"/config", nil, &read); code != http.StatusOK {
		t.Fatalf("GET settings: status %d", code)
	}
	for what, reply := range map[string]map[string]any{"PATCH reply": changed, "GET reply": read} {
		if b, _ := json.Marshal(reply); strings.Contains(string(b), settingsKey) || !strings.Contains(string(b), `"set":["service_api_key","unlock_phrase"]`) {
			t.Errorf("%s %s: want the secret-named setting listed in set and its value absent", what, b)
		}
	}
	if b, _ := json.Marshal(read["schema"]); !strings.Contains(string(b), `"service_api_key":{"type":"string","writeOnly":true}`) {
		t.Errorf("the schema core serves, %s, does not mark service_api_key writeOnly", b)
	}
	var refused map[string]any
	if code := manage(t, base, "PATCH", "/extensions/"+settingsPackage+"/config", map[string]any{"values": map[string]any{"service_api_key": "short"}}, &refused); code != http.StatusUnprocessableEntity {
		t.Errorf("PATCH of a 5-byte secret-named setting: status %d %v, want 422", code, refused)
	}
	sum := sha256.Sum256([]byte(settingsPhrase))
	got := waitEcho(t, base, `"greeting":"bonjour"`)
	if !strings.Contains(got, `"unlock_phrase":"sha256:`+hex.EncodeToString(sum[:])+`"`) {
		t.Errorf("the program's settings %s lack the writeOnly phrase", got)
	}
	if s := settingsStatus(status(t, base)); s.State != "active" || s.PID != pid || s.Restarts != 0 {
		t.Fatalf("after the change: %+v; want the same process, still active", s)
	}
	all := logs.waitFor(t, `testext: configured {"greeting":"bonjour"`)
	if strings.Contains(all, settingsPhrase) || !strings.Contains(all, `"unlock_phrase":"[redacted]"`) {
		t.Errorf("core's log holds the writeOnly phrase, or lacks the program's line about it:\n%s", all)
	}

	patchSettings(t, base, map[string]any{"close_attach": "once"})
	s := waitStatus(t, base, "a restart after the attach connection closed", func(s coreStatus) bool {
		c := settingsStatus(s)
		return c.State == "active" && c.PID != 0 && c.PID != pid
	})
	if c := settingsStatus(s); c.Restarts != 1 || !strings.Contains(c.LastError, "closed its attach connection") {
		t.Errorf("after the attach connection closed: %+v; want one restart naming it", c)
	}
	if got := waitEcho(t, base, `"close_attach":"once"`); !strings.Contains(got, `"greeting":"bonjour"`) {
		t.Errorf("the restarted program's settings are %s; want the latest", got)
	}
}

func TestIdleAttachedPackageStopsAndStartsAgainWithItsCurrentSettings(t *testing.T) {
	base, env, logs := settingsCore(t, 1000, "0.1.0")
	if r := runCLIAgreeing(t, env, "ext", "install", settingsPackage); r.code != 0 {
		t.Fatalf("ext install: %s", r)
	}
	first := waitStatus(t, base, "the package running", func(s coreStatus) bool { return settingsStatus(s).State == "active" })
	pid := settingsStatus(first).PID
	if got := echoedSettings(t, base); got != `{"greeting":"hello"}` {
		t.Fatalf("settings at the start: %s; want the schema's default", got)
	}
	idle := waitStatus(t, base, "the package stopped when idle", func(s coreStatus) bool { return settingsStatus(s).State == "idle" })
	if c := settingsStatus(idle); c.PID != 0 || c.Restarts != 0 || c.LastError != "" {
		t.Errorf("after the idle stop: %+v; want no process and no crash", c)
	}
	logs.waitFor(t, "idle for 1s; stopped until a request needs it")

	patchSettings(t, base, map[string]any{"greeting": "hola"})
	time.Sleep(500 * time.Millisecond)
	if c := settingsStatus(status(t, base)); c.State != "idle" || c.PID != 0 {
		t.Errorf("500ms after a settings change to the stopped package: %+v; want it still stopped", c)
	}

	if got := echoedSettings(t, base); got != `{"greeting":"hola"}` {
		t.Fatalf("settings after the request started the package again: %s; want the changed ones", got)
	}
	if c := settingsStatus(status(t, base)); c.PID == 0 || c.PID == pid || c.Restarts != 0 || c.LastError != "" {
		t.Errorf("after the request: %+v; want a new process, started without a crash", c)
	}
}

func TestPatchFromConfigureDoesNotStallTheStart(t *testing.T) {
	base, env, _ := settingsCore(t, 60000, "0.1.0", "0.2.0")
	if r := runCLIAgreeing(t, env, "ext", "install", settingsPackage, "--version", "0.1.0"); r.code != 0 {
		t.Fatalf("ext install 0.1.0: %s", r)
	}
	patchSettings(t, base, map[string]any{
		"patch_url":     base + "/v0/management/extensions/" + settingsPackage + "/config",
		"patch_key":     managementKey,
		"patch_version": "0.2.0", "patch_greeting": "from-configure",
	})
	start := time.Now()
	r := runCLIAgreeing(t, env, "ext", "install", settingsPackage, "--version", "0.2.0")
	if took := time.Since(start); r.code != 0 || took > 5*time.Second {
		t.Fatalf("ext install 0.2.0, whose first Configure changes the settings through core, took %s: %s", took.Round(time.Millisecond), r)
	}
	if c := status(t, base).current(); c.ID != settingsPackage || c.Version != "0.2.0" {
		t.Fatalf("current extension %+v; want 0.2.0", c)
	}
	waitEcho(t, base, `"greeting":"from-configure"`)
}
