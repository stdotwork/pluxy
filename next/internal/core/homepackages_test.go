package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	atticID   = "dddddddddddddddddddddddddddddddd"
	atticName = "attic"
)

func linkToAttic(t *testing.T, cfgPath string, pkgs ...link.HomePackage) {
	t.Helper()
	state := StateDir(cfgPath)
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := `{"home_id":"` + atticID + `","home_name":"` + atticName + `","name":"laptop","address":"http://127.0.0.1:1","token":"pxd_1234567890123456789012345678901234567890123456789012345678901234","core_id":"cccccccccccccccccccccccccccccccc","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}`
	writeTestFile(t, filepath.Join(state, homeLinkFile), linked)
	settings, err := json.Marshal(map[string]any{"home_id": atticID, "value": link.HomeSettings{Config: json.RawMessage(`{"routing":{}}`), Packages: pkgs}})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(state, link.HomeSettingsFile), string(settings))
}

func restartLinked(t *testing.T, c *Core, pkgs ...link.HomePackage) *Core {
	t.Helper()
	c.Stop()
	linkToAttic(t, c.opts.ConfigPath, pkgs...)
	next, err := Start(c.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.Stop)
	if home, linked := next.linkedHome(); !linked || home != atticName {
		t.Fatalf("the restarted core is linked to %q (%v), want %s", home, linked, atticName)
	}
	return next
}

func themeArchiveAs(t *testing.T, id, version string) []byte {
	t.Helper()
	manifest := strings.Replace(themeManifestAt(version), "acme/themes", id, 1)
	return archiveOf(t, []struct {
		name, body string
		mode       int64
	}{{"pluxy-extension.json", manifest, 0o644}, {"themes/dusk.json", `{"name": "` + strings.ReplaceAll(id, "/", "-") + `"}`, 0o644}})
}

func bundledThemesAs(t *testing.T, ids ...string) (index, digest string) {
	t.Helper()
	dir := t.TempDir()
	entries := map[string]any{}
	for i, id := range ids {
		arc := themeArchiveAs(t, id, "1.0.0")
		name := fmt.Sprintf("p%d.tar.gz", i)
		writeTestFile(t, filepath.Join(dir, name), string(arc))
		entries[id] = map[string]any{"title": id, "summary": "One theme.", "kinds": []string{"theme"},
			"releases": []any{map[string]any{"version": "1.0.0", "artifacts": map[string]any{"any": map[string]any{"url": name, "sha256": sha256Of(arc), "size": len(arc)}}}}}
	}
	body, err := json.Marshal(map[string]any{"registry_version": 1, "packages": entries})
	if err != nil {
		t.Fatal(err)
	}
	index = filepath.Join(dir, "index.json")
	writeTestFile(t, index, string(body))
	return index, sha256Of(body)
}

func startBundledDevice(t *testing.T, ids ...string) *Core {
	t.Helper()
	index, digest := bundledThemesAs(t, ids...)
	cfgPath, _ := upkeepConfig(t, map[string]any{}, nil)
	c, err := Start(Options{ConfigPath: cfgPath, Bundled: index, BundledDigest: digest})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func installBundled(t *testing.T, c *Core, id string, enable bool) {
	t.Helper()
	if _, err := c.Install(context.Background(), InstallRequest{ID: id, Registry: "bundled", Enable: enable}); err != nil {
		t.Fatalf("installing %s: %v", id, err)
	}
}

func homePackage(id string, enabled bool) link.HomePackage {
	return link.HomePackage{ID: id, Enabled: enabled}
}

func TestSetupOnALinkedDeviceLeavesTheHomesExtensionsToTheHome(t *testing.T) {
	device := startBundledDevice(t, "acme/themes", "acme/other", "acme/running")
	installBundled(t, device, "acme/running", true)
	c := restartLinked(t, device, homePackage("acme/themes", false), homePackage("acme/running", true))
	reply := c.ApplySetup(context.Background(), []string{"acme/themes", "acme/other", "acme/running"}, false, nil)
	if len(reply.Results) != 3 {
		t.Fatalf("setup apply = %+v, want a result for each pick", reply)
	}
	home, own, running := reply.Results[0], reply.Results[1], reply.Results[2]
	if home.Status != management.SetupApplyError || !strings.Contains(home.Error, "managed on your home "+atticName) {
		t.Errorf("setup apply of the home's extension = %+v, want an error naming the home %s", home, atticName)
	}
	if _, ok := c.cur.Load().pkgs["acme/themes"]; ok {
		t.Error("setup installed the extension the home has turned off")
	}
	if own.Status != management.SetupApplyDone {
		t.Errorf("setup apply of an extension the home does not have = %+v, want it installed", own)
	}
	if running.Status != management.SetupApplyDone || running.Package == nil || !running.Package.Enabled {
		t.Errorf("setup apply of the home's extension the device already runs = %+v, want it done as it is", running)
	}
}

func TestConnectingAToolOnALinkedDeviceLeavesItsHomesAddOnToTheHome(t *testing.T) {
	addon := clientPackages["claude-code"]
	device := startBundledDevice(t, addon)
	installBundled(t, device, addon, false)
	for name, tc := range map[string]struct {
		c    *Core
		next string
	}{
		"not installed, off on the home":            {restartLinked(t, startBundledDevice(t, addon), homePackage(addon, false)), "turn it on there"},
		"not installed yet, on on the home":         {restartLinked(t, startBundledDevice(t, "acme/other"), homePackage(addon, true)), "connect again once it has"},
		"installed and turned off, off on the home": {restartLinked(t, device, homePackage(addon, false)), "turn it on there"},
	} {
		t.Run(name, func(t *testing.T) {
			c := tc.c
			_, installedBefore := c.cur.Load().pkgs[addon]
			_, err := c.clientTool(context.Background(), "claude-code", "Claude Code", t.TempDir(), true)
			var refused *editError
			if !errors.As(err, &refused) || refused.status != http.StatusConflict || !strings.Contains(refused.Error(), "managed on your home "+atticName) || !strings.Contains(refused.Error(), tc.next) {
				t.Fatalf("connecting Claude Code = %v, want 409 naming the home %s and saying %q", err, atticName, tc.next)
			}
			p, installed := c.cur.Load().pkgs[addon]
			if installed != installedBefore || p.Enabled {
				t.Errorf("connecting changed the home's add-on: installed %v (was %v), enabled %v", installed, installedBefore, p.Enabled)
			}
		})
	}
}

func TestDisconnectingAToolOnALinkedDeviceKeepsTheHomesAddOn(t *testing.T) {
	addon := clientPackages["claude-code"]
	device := startBundledDevice(t, addon)
	installBundled(t, device, addon, true)
	c := restartLinked(t, device, homePackage(addon, true))
	logged := captureCoreLog(t)
	c.removeAddon("claude-code")
	if _, ok := c.cur.Load().pkgs[addon]; !ok {
		t.Fatal("disconnecting removed the add-on the home has")
	}
	if !strings.Contains(logged.String(), addon+" stays installed") || !strings.Contains(logged.String(), "managed on your home "+atticName) {
		t.Errorf("the log does not say why the add-on stays:\n%s", logged.String())
	}
}

func connectedWithItsAddOn(t *testing.T, then func(h http.Handler)) (*Core, string, string) {
	t.Helper()
	home := connectHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, servingCore)
	c, err := Start(Options{ConfigPath: path, SafeMode: true, Program: agentProgram})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	installClientTools(t, c.Management())
	settings := filepath.Join(home, ".claude", "settings.json")
	original := "{\n  \"theme\": \"dark\"\n}\n"
	writeTestFile(t, settings, original)
	if code, _, body := connectCall(t, c.Management(), "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	then(c.Management())
	return c, settings, original
}

func TestDisconnectingAToolWhoseAddOnIsTurnedOffStillPutsItsFilesBack(t *testing.T) {
	addon := clientPackages["claude-code"]
	for name, linked := range map[string]bool{"on its own": false, "linked, off on the home": true} {
		t.Run(name, func(t *testing.T) {
			c, settings, original := connectedWithItsAddOn(t, func(h http.Handler) {
				if rec := manageCall(t, h, http.MethodPost, "/packages/pluxy/claude-code/disable", ""); rec.Code != http.StatusOK {
					t.Fatalf("turning the add-on off = %d %s", rec.Code, rec.Body)
				}
			})
			if linked {
				c = restartLinked(t, c, homePackage(addon, false))
			}
			code, reply, body := connectCall(t, c.Management(), "disconnect", "claude-code")
			if code != http.StatusOK || reply.Client.ConnectedByPluxy {
				t.Fatalf("disconnect with the add-on turned off = %d %s", code, body)
			}
			if b, _ := os.ReadFile(settings); string(b) != original {
				t.Errorf("settings after disconnect = %q, want %q", b, original)
			}
			if p, ok := c.cur.Load().pkgs[addon]; linked && (!ok || p.Enabled) {
				t.Errorf("disconnecting changed the home's add-on: installed %v, enabled %v", ok, p.Enabled)
			}
		})
	}
}

func TestDisconnectingAToolWhoseAddOnTheHomeHasAndTheDeviceLacksSaysWhatToDo(t *testing.T) {
	addon := clientPackages["claude-code"]
	for name, tc := range map[string]struct {
		home link.HomePackage
		next string
	}{
		"off on the home": {homePackage(addon, false), "turn it on there and this device installs it"},
		"on on the home":  {homePackage(addon, true), "this device installs it by itself"},
	} {
		t.Run(name, func(t *testing.T) {
			c, settings, _ := connectedWithItsAddOn(t, func(h http.Handler) {
				manageCall(t, h, http.MethodDelete, "/packages/pluxy/claude-code", "")
			})
			if _, ok := c.cur.Load().pkgs[addon]; ok {
				t.Fatal("the add-on is still installed")
			}
			before, _ := os.ReadFile(settings)
			c = restartLinked(t, c, tc.home)
			code, _, body := connectCall(t, c.Management(), "disconnect", "claude-code")
			if code != http.StatusConflict || !strings.Contains(body, "managed on your home "+atticName) || !strings.Contains(body, tc.next) || strings.Contains(body, "pluxy connects") {
				t.Fatalf("disconnect without the add-on = %d %s, want 409 naming the home %s, saying %q and not talking of connecting", code, body, atticName, tc.next)
			}
			if after, _ := os.ReadFile(settings); string(after) != string(before) {
				t.Errorf("a refused disconnect changed the settings:\n%s", after)
			}
			if _, ok := c.cur.Load().pkgs[addon]; ok {
				t.Error("disconnecting installed the add-on the home manages")
			}
		})
	}
}

func TestTakingAToolsAgentToolsOutWhoseAddOnIsTurnedOffStillWorks(t *testing.T) {
	addon := clientPackages["claude-code"]
	for name, linked := range map[string]bool{"on its own": false, "linked, off on the home": true} {
		t.Run(name, func(t *testing.T) {
			c, settings, _ := connectedWithItsAddOn(t, func(h http.Handler) {
				if rec := manageCall(t, h, http.MethodPost, "/packages/pluxy/claude-code/disable", ""); rec.Code != http.StatusOK {
					t.Fatalf("turning the add-on off = %d %s", rec.Code, rec.Body)
				}
			})
			if b, _ := os.ReadFile(settings); !strings.Contains(string(b), "mcp__pluxy") {
				t.Fatalf("the control failed: connect did not add the agent tools:\n%s", b)
			}
			if linked {
				c = restartLinked(t, c, homePackage(addon, false))
			}
			code, reply, body := agentToolsCall(t, c.Management(), "claude-code", `{"on":false}`)
			if code != http.StatusOK || reply.Client.AgentTools != management.AgentToolsOff {
				t.Fatalf("agent tools off with the add-on turned off = %d %s", code, body)
			}
			if b, _ := os.ReadFile(settings); strings.Contains(string(b), "mcp__pluxy") {
				t.Errorf("settings after agent tools off still hold pluxy's permissions:\n%s", b)
			}
			if p, ok := c.cur.Load().pkgs[addon]; !ok || p.Enabled {
				t.Errorf("taking the agent tools out changed the add-on: installed %v, enabled %v", ok, p.Enabled)
			}
			if code, _, body := agentToolsCall(t, c.Management(), "claude-code", `{"on":true}`); code != http.StatusConflict {
				t.Errorf("agent tools on with the add-on turned off = %d %s, want it to need the add-on turned on", code, body)
			}
		})
	}
}

func TestTakingAToolsAgentToolsOutWhoseAddOnTheHomeHasAndTheDeviceLacksSaysWhatToDo(t *testing.T) {
	addon := clientPackages["claude-code"]
	for name, tc := range map[string]struct {
		home link.HomePackage
		next string
	}{
		"off on the home": {homePackage(addon, false), "turn it on there and this device installs it, then try again, or take pluxy's agent tools out of Claude Code's own files by hand"},
		"on on the home":  {homePackage(addon, true), "this device installs it by itself: try again once it has"},
	} {
		t.Run(name, func(t *testing.T) {
			c, settings, _ := connectedWithItsAddOn(t, func(h http.Handler) {
				manageCall(t, h, http.MethodDelete, "/packages/pluxy/claude-code", "")
			})
			before, _ := os.ReadFile(settings)
			c = restartLinked(t, c, tc.home)
			code, _, body := agentToolsCall(t, c.Management(), "claude-code", `{"on":false}`)
			if code != http.StatusConflict || !strings.Contains(body, "managed on your home "+atticName) || !strings.Contains(body, tc.next) || strings.Contains(body, "connect it again") || strings.Contains(body, "pluxy connects") {
				t.Fatalf("agent tools off without the add-on = %d %s, want 409 naming the home %s and saying %q", code, body, atticName, tc.next)
			}
			if after, _ := os.ReadFile(settings); string(after) != string(before) {
				t.Errorf("a refused agent tools off changed the settings:\n%s", after)
			}
			if _, ok := c.cur.Load().pkgs[addon]; ok {
				t.Error("taking the agent tools out installed the add-on the home manages")
			}
		})
	}
}

func TestTheSwitchFromCLIProxyAPIOnALinkedDeviceLeavesTheHomesExtensionsToTheHome(t *testing.T) {
	index, _ := bundledThemesAs(t, "pluxy/claude")
	e := newSwitchEnvWith(t, "", "", func(cfgPath string) {
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		cfg["packages"] = map[string]any{"registries": []map[string]string{{"name": "acme", "url": index}}}
		b, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, cfgPath, string(b))
		linkToAttic(t, cfgPath, homePackage("pluxy/claude", false))
	})
	code, rep, body := e.switchCPA(true)
	if code != http.StatusOK {
		t.Fatalf("dry run: %d %s", code, body)
	}
	s := stepOf(rep, "install pluxy/claude")
	if s == nil || s.Status != management.SwitchStepSkipped || !strings.Contains(s.Detail, "managed on your home "+atticName) || !strings.Contains(s.Detail, "2 accounts need it") {
		t.Fatalf("install step %+v (steps %v), want it skipped, naming the home %s", s, stepStatuses(rep), atticName)
	}
}

func TestAMovedSettingOnALinkedDeviceWaitsForTheHomeToTurnItsPackageOn(t *testing.T) {
	dir := t.TempDir()
	first := trialCore(t, dir)
	pkg := settingsMovedToPackages[0].pkg
	installFolder(t, first, keeperFolder(t), false)
	if _, err := first.SetEnabled(pkg, false); err != nil {
		t.Fatal(err)
	}
	logged := captureCoreLog(t)
	c := restartLinked(t, first, homePackage(pkg, false))
	k := movingKeeper{c: c, path: filepath.Join(dir, "config.json"), pkg: pkg}
	c.moved.moving.Lock()
	t.Cleanup(c.moved.moving.Unlock)
	k.writeIgnition(t, map[string]any{"enabled": true, "start_hour": 6})
	c.moveSettingsHeld(context.Background())
	c.moveSettingsHeld(context.Background())
	if p := c.cur.Load().pkgs[pkg]; p.Enabled {
		t.Fatal("the move turned on the package the home has turned off")
	}
	if _, left := k.ignition(t); !left {
		t.Fatal("routing.ignition left the config although its package stays off")
	}
	if strings.Contains(logged.String(), "turned on package "+pkg) {
		t.Errorf("the move turned on the package the home has turned off:\n%s", logged.String())
	}
	if n := strings.Count(logged.String(), "which is managed on your home "+atticName); n != 1 {
		t.Errorf("the log says %d times why the setting waits, want once:\n%s", n, logged.String())
	}
}

func TestAutomaticUpdatesOnALinkedDeviceLeaveTheHomesExtensionsToTheHome(t *testing.T) {
	acme := newKeyPair(t)
	reg := newVersionedRegistry(t)
	reg.key, reg.tier = &acme, packages.TierVerified
	reg.publish("1.0.0")
	pk := homeRegistry(reg)
	pk["update_check"], pk["auto_update"] = true, true
	h := startUpkeepCore(t, pk, nil)
	h.expect(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": acme.Public}, http.StatusOK)
	h.installThemes(t, "1.0.0")
	reg.publish("1.1.0", "1.0.0")
	logged := captureCoreLog(t)
	c := restartLinked(t, h.c, homePackage("acme/themes", true))

	check, reply := c.checkUpdates(context.Background())
	if len(reply.Updates) != 1 || reply.Updates[0].Version != "1.1.0" {
		t.Fatalf("the check offers %+v, want 1.1.0", reply.Updates)
	}
	c.autoUpdate(context.Background(), check)
	if p := c.cur.Load().pkgs["acme/themes"]; p.Version != "1.0.0" {
		t.Errorf("the device updated the home's extension to %s on its own", p.Version)
	}
	if strings.Contains(logged.String(), "updating package acme/themes") {
		t.Errorf("the device tried to update the home's extension:\n%s", logged.String())
	}
}

func TestRollingBackTheHomesExtensionOnALinkedDeviceIsRefused(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.1.0", "1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	h.installThemes(t, "1.0.0")
	h.installThemes(t, "1.1.0")
	c := restartLinked(t, h.c, homePackage("acme/themes", true))
	rec := manageCall(t, c.Management(), http.MethodPost, "/packages/acme/themes/rollback", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "managed on your home "+atticName) {
		t.Errorf("rolling back the home's extension = %d %s, want 409 naming the home %s", rec.Code, rec.Body, atticName)
	}
	if p := c.cur.Load().pkgs["acme/themes"]; p.Version != "1.1.0" {
		t.Errorf("the device rolled the home's extension back to %s", p.Version)
	}
}

func TestPinningAnotherVersionOfTheHomesExtensionOnALinkedDeviceIsRefusedBeforeAnythingIsFetched(t *testing.T) {
	device := startBundledDevice(t, "acme/themes")
	installBundled(t, device, "acme/themes", true)
	c := restartLinked(t, device, homePackage("acme/themes", true))
	_, err := c.Pin(context.Background(), "acme/themes", management.PinRequest{Version: "9.9.9"})
	var held *homePackageError
	if !errors.As(err, &held) || held.home != atticName {
		t.Fatalf("pinning another version of the home's extension = %v, want it refused as managed on the home %s", err, atticName)
	}
	if p := c.cur.Load().pkgs["acme/themes"]; p.Version != "1.0.0" || p.Pinned {
		t.Errorf("the refused pin changed the extension: version %s, pinned %v", p.Version, p.Pinned)
	}
	v, err := c.Pin(context.Background(), "acme/themes", management.PinRequest{})
	if err != nil || !v.Pinned {
		t.Errorf("pinning the version the device runs = %+v, %v, want it pinned: a pin stays the device's own", v, err)
	}
}
