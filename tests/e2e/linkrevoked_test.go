package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeAddOnRegistry(t *testing.T, pack, keyBase string, versions ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "coding-tools", "claude-code", "pluxy-extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		App struct {
			Programs map[string]string `json:"programs"`
		} `json:"app"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	program := manifest.App.Programs[platform]
	body, err := os.ReadFile(filepath.Join(clientAddOnPrograms(t, "claude-code"), filepath.Base(program)))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	releases := []any{}
	for _, version := range versions {
		doc["version"] = version
		m, _ := json.Marshal(doc)
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, f := range []struct {
			name string
			mode int64
			body []byte
		}{{"pluxy-extension.json", 0o644, m}, {program, 0o755, body}} {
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
		name := "pluxy-claude-code-" + version + ".tar.gz"
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(buf.Bytes())
		releases = append(releases, map[string]any{"version": version, "artifacts": map[string]any{
			platform: map[string]any{"url": name, "sha256": hex.EncodeToString(sum[:]), "size": buf.Len()}}})
	}
	index, _ := json.Marshal(map[string]any{"registry_version": 1, "packages": map[string]any{claudeCodeAddOn: map[string]any{
		"title": "Claude Code", "summary": "Points Claude Code at pluxy.", "kind": "client", "kinds": []string{"client"},
		"tier": "verified", "permissions": []string{}, "releases": releases}}})
	path := filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, index, 0o644); err != nil {
		t.Fatal(err)
	}
	runTool(t, pack, "-sign", path, "-sign-key", keyBase+".key")
	return path
}

type revokedAddOnPair struct {
	home, dev     linkCore
	settings      string
	revokeOnDev   func()
	deviceVersion func() string
}

func linkedPairWithAddOnVersions(t *testing.T, pinOnDevice bool) revokedAddOnPair {
	t.Helper()
	pack := buildPackTool(t)
	keyBase := filepath.Join(t.TempDir(), "test")
	runTool(t, pack, "-keygen", keyBase)
	homeIndex := writeAddOnRegistry(t, pack, keyBase, "0.2.0", "0.1.0")
	devIndex := writeAddOnRegistry(t, pack, keyBase, "0.2.0", "0.1.0")

	homeBase, homePath, _ := runCoreArgs(t, map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"models":   map[string]any{"catalogue_refresh": false},
		"packages": map[string]any{"registries": []any{map[string]any{"name": "test", "url": homeIndex}}}})
	home := linkCore{base: homeBase, state: filepath.Join(filepath.Dir(homePath), "state"),
		env: []string{"PLUXY_URL=" + homeBase, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	installFromRegistry := func(c linkCore) {
		t.Helper()
		if r := c.cli(t, "ext", "keys", "add", "test", keyBase+".pub"); r.code != 0 {
			t.Fatalf("pluxy ext keys add: %s", r)
		}
		if r := c.cli(t, "ext", "install", claudeCodeAddOn+"@0.1.0"); r.code != 0 {
			t.Fatalf("pluxy ext install %s@0.1.0: %s", claudeCodeAddOn, r)
		}
	}
	installFromRegistry(home)
	dev, settings, _ := startConnectedClaudeCodeDevice(t, []any{map[string]any{"name": "test", "url": devIndex}}, installFromRegistry)
	if pinOnDevice {
		if r := dev.cli(t, "ext", "pin", claudeCodeAddOn); r.code != 0 {
			t.Fatalf("pluxy ext pin %s on the device: %s", claudeCodeAddOn, r)
		}
	}
	linkDevice(t, home, dev)
	version := func() string {
		p, _ := devicePackage(t, dev.base, claudeCodeAddOn)
		return p.Version
	}
	revoke := func() {
		t.Helper()
		editIndexFields(t, devIndex, func(fields map[string]json.RawMessage) {
			fields["revoked"] = json.RawMessage(`[{"id": "` + claudeCodeAddOn + `", "versions": ["0.1.0"], "reason": "` + revocationReason + `"}]`)
		})
		runTool(t, pack, "-sign", devIndex, "-sign-key", keyBase+".key")
		if r := dev.cli(t, "ext", "available"); r.code != 0 {
			t.Fatalf("pluxy ext available: %s", r)
		}
		if p, ok := devicePackage(t, dev.base, claudeCodeAddOn); !ok || !strings.Contains(p.Revoked, revocationReason) || p.Home == "" {
			t.Fatalf("the control failed: the device's add-on is %+v (installed %v), want it revoked and its home's", p, ok)
		}
	}
	return revokedAddOnPair{home: home, dev: dev, settings: settings, revokeOnDev: revoke, deviceVersion: version}
}

func TestADeviceWhoseHomeManagesARevokedAddOnFollowsTheHomeToAFixedVersion(t *testing.T) {
	t.Parallel()
	p := linkedPairWithAddOnVersions(t, false)
	p.revokeOnDev()

	for _, command := range [][]string{{"tool", "disconnect", "claude-code"}, {"tool", "agent-tools", "claude-code", "off"}} {
		r := p.dev.cli(t, command...)
		t.Logf("pluxy %s on the device with the add-on revoked: exit %d, %s", strings.Join(command, " "), r.code, strings.TrimSpace(r.stderr))
		if r.code != 6 || !strings.Contains(r.stderr, "was revoked") || !strings.Contains(r.stderr, "pluxy ext update "+claudeCodeAddOn+" there") || strings.Contains(r.stderr, "ext remove") {
			t.Errorf("pluxy %s with the add-on revoked and managed on the home: %s", strings.Join(command, " "), r)
		}
	}

	started := time.Now()
	if r := p.home.cli(t, "ext", "update", claudeCodeAddOn); r.code != 0 {
		t.Fatalf("pluxy ext update %s on the home: %s", claudeCodeAddOn, r)
	}
	within(t, 60*time.Second, "the device moves to the version its home updated to", func() bool { return p.deviceVersion() == "0.2.0" })
	t.Logf("the device moved to 0.2.0 %s after the home's update", time.Since(started).Round(100*time.Millisecond))
	within(t, 30*time.Second, "the device turns the fixed add-on on as its home has it", func() bool {
		pkg, _ := devicePackage(t, p.dev.base, claudeCodeAddOn)
		return pkg.Enabled && pkg.Revoked == ""
	})
	if r := p.dev.cli(t, "tool", "disconnect", "claude-code"); r.code != 0 {
		t.Errorf("pluxy tool disconnect once the device runs the home's fixed add-on: %s", r)
	}
	if b, _ := os.ReadFile(p.settings); strings.Contains(string(b), "mcp__pluxy") {
		t.Errorf("disconnect left pluxy in the settings:\n%s", b)
	}
}

func TestADeviceKeepsAPinnedRevokedAddOnUntilUnpinned(t *testing.T) {
	t.Parallel()
	p := linkedPairWithAddOnVersions(t, true)
	p.revokeOnDev()

	r := p.dev.cli(t, "tool", "disconnect", "claude-code")
	t.Logf("pluxy tool disconnect on the device with the add-on revoked and pinned: exit %d, %s", r.code, strings.TrimSpace(r.stderr))
	if r.code != 6 || !strings.Contains(r.stderr, "pluxy ext unpin "+claudeCodeAddOn) {
		t.Errorf("pluxy tool disconnect with the add-on revoked and pinned = %s, want it to say to unpin", r)
	}

	if r := p.home.cli(t, "ext", "update", claudeCodeAddOn); r.code != 0 {
		t.Fatalf("pluxy ext update %s on the home: %s", claudeCodeAddOn, r)
	}
	time.Sleep(10 * time.Second)
	if v := p.deviceVersion(); v != "0.1.0" {
		t.Fatalf("the device moved a pinned add-on to %s", v)
	}
	if r := p.dev.cli(t, "ext", "unpin", claudeCodeAddOn); r.code != 0 {
		t.Fatalf("pluxy ext unpin %s on the device: %s", claudeCodeAddOn, r)
	}
	within(t, 60*time.Second, "the device follows your home once unpinned", func() bool { return p.deviceVersion() == "0.2.0" })
}
