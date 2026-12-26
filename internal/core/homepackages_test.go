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

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/management"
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

func TestAPersonOnALinkedDeviceCanInstallAnExtensionTheHomeRunsAndTheDeviceLacks(t *testing.T) {
	c := restartLinked(t, startBundledDevice(t, "acme/themes", "acme/off"), homePackage("acme/themes", true), homePackage("acme/off", false))
	if v, err := c.Install(context.Background(), InstallRequest{ID: "acme/themes", Registry: "bundled", Enable: true}); err != nil || !v.Enabled {
		t.Errorf("installing what the home runs = %+v, %v; want it installed and on", v, err)
	}
	var refused *homePackageError
	if _, err := c.Install(context.Background(), InstallRequest{ID: "acme/off", Registry: "bundled", Enable: true}); !errors.As(err, &refused) {
		t.Errorf("installing what the home has turned off = %v, want it left to the home", err)
	}
}

func linkedDeviceRunningTheHomesThemes(t *testing.T) *Core {
	t.Helper()
	c := restartLinked(t, startBundledDevice(t, "acme/themes"), homePackage("acme/themes", true))
	waitUntil(t, "the device installed your home's extension by itself", func() bool { return c.cur.Load().pkgs["acme/themes"].Enabled })
	return c
}

func commitThemes(t *testing.T, c *Core, req InstallRequest, checkHome bool, alter func(*packages.Staged)) (PackageView, error) {
	t.Helper()
	staged, err := c.fetch(context.Background(), packages.Request{Source: packages.Source{Kind: packages.SourceRegistry, Registry: "bundled", ID: "acme/themes"}, Trial: req.Trial})
	if err != nil {
		t.Fatal(err)
	}
	if alter != nil {
		alter(staged)
	}
	return c.commit(staged, req, checkHome)
}

func TestInstallingWhatTheDeviceJustInstalledForItsHomeSucceedsAndChangesNothing(t *testing.T) {
	c := linkedDeviceRunningTheHomesThemes(t)
	before := c.cur.Load()
	v, err := c.Install(context.Background(), InstallRequest{ID: "acme/themes", Registry: "bundled", Enable: true})
	if err != nil || !v.Enabled || v.Version != "1.0.0" {
		t.Errorf("installing what the device just installed = %+v, %v; want it installed and on", v, err)
	}
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	otherTrust := func(s *packages.Staged) { s.Tier, s.Signer = packages.TierUnverified, "someone" }
	if _, err := commitThemes(t, c, InstallRequest{Enable: true}, true, otherTrust); err != nil {
		t.Errorf("installing the same copy with another trust = %v, want it done as it is", err)
	}
	if c.cur.Load() != before {
		t.Error("a person's install of what the device already has changed its state")
	}
	if _, err := commitThemes(t, c, InstallRequest{Enable: true}, false, otherTrust); err != nil {
		t.Errorf("installing the same copy for the home = %v", err)
	}
	if p := c.cur.Load().pkgs["acme/themes"]; p.Signer != "someone" {
		t.Errorf("installing for the home recorded the signer %q, want the new one", p.Signer)
	}
}

func TestAPersonsInstallThatWouldChangeTheHomesExtensionIsRefused(t *testing.T) {
	c := linkedDeviceRunningTheHomesThemes(t)
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	refused := func(t *testing.T, req InstallRequest, alter func(*packages.Staged)) {
		t.Helper()
		before := c.cur.Load()
		var held *homePackageError
		if _, err := commitThemes(t, c, req, true, alter); !errors.As(err, &held) {
			t.Errorf("the install = %v, want it left to the home", err)
		}
		if c.cur.Load() != before {
			t.Error("the refused install changed the device's state")
		}
	}
	for name, tc := range map[string]struct {
		req   InstallRequest
		alter func(*packages.Staged)
	}{
		"another version":                 {alter: func(s *packages.Staged) { s.Version = "2.0.0" }},
		"the same version, other files":   {alter: func(s *packages.Staged) { s.SHA256 = strings.Repeat("0", 64) }},
		"another source":                  {alter: func(s *packages.Staged) { s.Source.Registry, s.Registry = "other", "other" }},
		"a trial":                         {req: InstallRequest{Trial: true}},
		"the same copy, asked to replace": {req: InstallRequest{Replace: true}},
	} {
		tc.req.Enable = true
		t.Run(name, func(t *testing.T) { refused(t, tc.req, tc.alter) })
	}
	if _, err := c.setEnabled("acme/themes", false); err != nil {
		t.Fatal(err)
	}
	t.Run("installed but turned off", func(t *testing.T) { refused(t, InstallRequest{Enable: true}, nil) })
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

func TestAHomeThatDisconnectsItsToolLeavesTheDevicesAddOnOn(t *testing.T) {
	addon := clientPackages["claude-code"]
	device := startBundledDevice(t, addon, "acme/themes")
	installBundled(t, device, addon, true)
	installBundled(t, device, "acme/themes", true)
	device.Stop()
	device.opts.SafeMode = true
	c := restartLinked(t, device, homePackage(addon, true), homePackage("acme/themes", true))
	follow := func(home map[string]link.HomePackage) (addonOn, themesOn bool) {
		c.lentProviders.followHome(c.cur.Load(), home, true)
		pkgs := c.cur.Load().pkgs
		return pkgs[addon].Enabled, pkgs["acme/themes"].Enabled
	}
	both := map[string]link.HomePackage{addon: homePackage(addon, true), "acme/themes": homePackage("acme/themes", true)}
	if a, th := follow(both); !a || !th {
		t.Fatalf("with both on at the home: add-on %v, themes %v", a, th)
	}
	if a, th := follow(map[string]link.HomePackage{}); !a || th {
		t.Errorf("once the home has neither: add-on on %v, themes on %v; want the tool on this computer to keep its add-on and the themes off", a, th)
	}
	if a, _ := follow(both); !a {
		t.Fatal("the add-on is off")
	}
	if a, _ := follow(map[string]link.HomePackage{addon: homePackage(addon, false)}); a {
		t.Error("the home turned the add-on off, and the device left it on")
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
	for name, linked := range map[string]bool{"on its own": false, "linked, off on your home": true} {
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
	for name, linked := range map[string]bool{"on its own": false, "linked, off on your home": true} {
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

func TestARevokedAddOnSaysWhatAPersonCanDoWhereItsHomeManagesIt(t *testing.T) {
	addon := clientPackages["claude-code"]
	const whyRevoked = "pluxy/claude-code 0.1.0 was revoked by test: it was withdrawn"
	cases := []struct {
		name       string
		linked     bool
		homeRuns   string
		pinned     bool
		want, deny []string
	}{
		{name: "on its own", want: []string{"update it to "}, deny: []string{"managed on your home"}},
		{name: "your home runs the same version", linked: true, homeRuns: "0.1.0",
			want: []string{"managed on your home " + atticName, "this device cannot update it itself", "pluxy ext update " + addon + " there", "installs the version your home runs"},
			deny: []string{"update it to ", "ext remove", "unpin"}},
		{name: "your home runs another version", linked: true, homeRuns: "0.2.0",
			want: []string{"managed on your home " + atticName, "your home runs 0.2.0", "once a registry this device uses offers it"},
			deny: []string{"update it to ", "ext remove", "unpin", "pluxy ext update"}},
		{name: "your home does not say which version", linked: true, homeRuns: "",
			want: []string{"managed on your home " + atticName, "has not told this device which version it runs", "pluxy ext remove " + addon + " there"},
			deny: []string{"update it to ", "unpin"}},
		{name: "pinned here", linked: true, homeRuns: "0.1.0", pinned: true,
			want: []string{"managed on your home " + atticName, "it is pinned here", "pluxy ext unpin " + addon, "pluxy ext update " + addon + " there"},
			deny: []string{"update it to ", "ext remove"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := connectedWithItsAddOn(t, func(h http.Handler) {})
			c.pkgOps.Lock()
			c.reloading.Lock()
			err := c.transact(true, "revoking", func(st packages.State) {
				p := st[addon]
				p.Enabled, p.Revoked, p.Pinned = false, whyRevoked, tc.pinned
				st[addon] = p
			}, nil, nil)
			c.reloading.Unlock()
			c.pkgOps.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if tc.linked {
				entry := homePackage(addon, true)
				entry.Version = tc.homeRuns
				c = restartLinked(t, c, entry)
			}
			ask := map[string]func() (int, string){
				"connect": func() (int, string) {
					code, _, body := connectCall(t, c.Management(), "connect", "claude-code")
					return code, body
				},
				"disconnect": func() (int, string) {
					code, _, body := connectCall(t, c.Management(), "disconnect", "claude-code")
					return code, body
				},
				"agent tools": func() (int, string) {
					code, _, body := agentToolsCall(t, c.Management(), "claude-code", `{"on":false}`)
					return code, body
				},
			}
			for what, do := range ask {
				code, body := do()
				if code != http.StatusConflict || !strings.Contains(body, "was revoked") {
					t.Fatalf("%s with the add-on revoked = %d %s, want 409 saying it was revoked", what, code, body)
				}
				for _, want := range tc.want {
					if !strings.Contains(body, want) {
						t.Errorf("%s with the add-on revoked (%s) = %s, want it to contain %q", what, tc.name, body, want)
					}
				}
				for _, deny := range tc.deny {
					if strings.Contains(body, deny) {
						t.Errorf("%s with the add-on revoked (%s) = %s, want it not to contain %q", what, tc.name, body, deny)
					}
				}
				if byHand := strings.Contains(body, "by hand"); byHand != (tc.linked && what != "connect") {
					t.Errorf("%s with the add-on revoked (%s) = %s, want the by-hand way to undo exactly for disconnect and agent tools on a device", what, tc.name, body)
				}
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
