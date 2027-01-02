package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

func parsedConfig(t *testing.T, doc string) *server.Config {
	t.Helper()
	cfg, err := server.ParseConfig([]byte(doc), filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

const homeConfig = `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key",
	"routing":{"strategy":"fill-first","max_attempts":4,"chains":{"smart":[{"model":"m-a"},{"model":"m-b"}]}},
	"extensions":{"acme/one":{"model_alias":[{"name":"m-a","alias":"fast"}],"idle_stop_ms":5},"acme/quiet":{"idle_stop_ms":7}},
	"logs":{"to_file":true},"proxy_url":"http://127.0.0.1:3128"}`

const deviceConfig = `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key",
	"routing":{"strategy":"round-robin","chains":{"own":[{"model":"m-c"},{"model":"m-d"}]}},
	"extensions":{"acme/one":{"excluded_models":["m-x"],"idle_stop_ms":9},"acme/mine":{"model_alias":[{"name":"m-d","alias":"mine"}]}},
	"logs":{"to_file":false}}`

func TestTheHomeSharesOnlyWhatItOwnsAndADeviceKeepsTheRest(t *testing.T) {
	owned := homeOwnedOf(parsedConfig(t, homeConfig))
	raw, err := json.Marshal(owned)
	if err != nil {
		t.Fatal(err)
	}
	for _, own := range []string{"logs", "proxy_url", "listen", "client_keys", "management_key", "idle_stop_ms"} {
		if strings.Contains(string(raw), `"`+own+`"`) {
			t.Errorf("the home shares %s, which each device keeps: %s", own, raw)
		}
	}
	if _, ok := owned.Extensions["acme/quiet"]; ok {
		t.Errorf("an extension with no model rules is shared: %s", raw)
	}

	o, err := parseHomeOwned(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg := parsedConfig(t, deviceConfig)
	o.apply(cfg)
	if cfg.Routing.Strategy != "fill-first" || cfg.Routing.MaxAttempts != 4 || len(cfg.Routing.Chains) != 1 || cfg.Routing.Chains["smart"] == nil {
		t.Errorf("the device's routing = %+v, want the home's", cfg.Routing)
	}
	one := cfg.Extensions["acme/one"]
	if len(one.ModelAlias) != 1 || one.ModelAlias[0].Alias != "fast" || len(one.ExcludedModels) != 0 || one.IdleStopMS == nil || *one.IdleStopMS != 9 {
		t.Errorf("acme/one on the device = %+v, want the home's model rules and the device's own idle_stop_ms", one)
	}
	if mine := cfg.Extensions["acme/mine"]; len(mine.ModelAlias) != 0 {
		t.Errorf("acme/mine keeps the device's own aliases %+v while the home owns model settings", mine.ModelAlias)
	}
	if cfg.Logs.ToFile {
		t.Error("the device's logs follow the home")
	}

	for _, bad := range []string{
		`{"routing":{"strategy":"no-such-strategy"}}`,
		`{"routing":{},"extensions":{"not an id":{}}}`,
		`{"routing":{},"extensions":{"acme/one":{"model_alias":[{"name":"","alias":"x"}]}}}`,
		`[]`,
	} {
		if _, err := parseHomeOwned(json.RawMessage(bad)); err == nil {
			t.Errorf("settings %s were taken, want them refused", bad)
		}
	}
}

func startCoreWith(t *testing.T, doc string) (*Core, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, path
}

func chainsOf(t *testing.T, c *Core) management.ChainsReply {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/chains", "")
	var r management.ChainsReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
		t.Fatalf("GET /chains = %d %s", rec.Code, rec.Body)
	}
	return r
}

func settingsOf(t *testing.T, c *Core) management.Settings {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/settings", "")
	var s management.Settings
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
		t.Fatalf("GET /settings = %d %s", rec.Code, rec.Body)
	}
	return s
}

func chainNames(r management.ChainsReply) []string {
	var out []string
	for _, c := range r.Chains {
		out = append(out, c.Name)
	}
	return out
}

func TestADeviceAppliesItsHomesSettingsAndGetsItsOwnBackWhenUnlinked(t *testing.T) {
	setTestHome(t)
	home, _ := startCoreWith(t, homeConfig)
	device, devicePath := startCoreWith(t, deviceConfig)
	homeName := home.node.Status().Name
	sub := device.events.Subscribe([]string{management.EventConfigChanged}, "")
	t.Cleanup(sub.Close)

	linkCores(t, home, device)
	waitFor(t, "the device routes with the home's chains", func() bool {
		return slices.Equal(chainNames(chainsOf(t, device)), []string{"smart"})
	})
	if r := chainsOf(t, device); r.Home != homeName {
		t.Errorf("GET /chains on the device says home %q, want %q", r.Home, homeName)
	}
	s := settingsOf(t, device)
	if s.Routing.Strategy != "fill-first" || len(s.Extensions["acme/one"].ModelAlias) != 1 || s.Logs.ToFile {
		t.Errorf("the device's settings = %+v, want the home's routing and aliases and its own logs", s)
	}
	if got := device.Config().Routing.Chains["smart"]; len(got) != 2 || got[0].Model != "m-a" {
		t.Errorf("the device's router has chain %+v, want the home's", got)
	}
	if changed, _ := awaitEvent[management.ConfigChanged](t, sub, management.EventConfigChanged); !slices.Contains(changed.Sections, "routing") || changed.Reason != homeSettingsWhy {
		t.Errorf("config.changed = %+v, want the routing section, from the home's settings", changed)
	}

	rec := manageCall(t, device.Management(), http.MethodGet, "/settings/schema", "")
	var schema management.SettingsSchema
	if err := json.Unmarshal(rec.Body.Bytes(), &schema); err != nil {
		t.Fatal(err)
	}
	for _, st := range schema.Settings {
		owned := strings.HasPrefix(st.Name, "routing.") || strings.HasPrefix(st.Name, "extensions.")
		if owned != (st.Home == homeName) {
			t.Errorf("schema setting %s says home %q", st.Name, st.Home)
		}
	}

	for _, c := range []struct{ method, path, body string }{
		{http.MethodPatch, "/settings", `{"routing":{"strategy":"round-robin"}}`},
		{http.MethodPatch, "/settings", `{"extensions":{"acme/one":{"model_alias":[]}}}`},
		{http.MethodPut, "/chains/smart", `{"steps":[{"model":"m-a"}]}`},
		{http.MethodDelete, "/chains/smart", ""},
	} {
		rec := manageCall(t, device.Management(), c.method, c.path, c.body)
		if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), homeName) {
			t.Errorf("%s %s %s on the device = %d %s, want 409 naming the home", c.method, c.path, c.body, rec.Code, rec.Body)
		}
	}
	if rec := manageCall(t, device.Management(), http.MethodPatch, "/settings", `{"logs":{"to_file":true}}`); rec.Code != http.StatusOK {
		t.Errorf("a device's own setting = %d %s, want it changed", rec.Code, rec.Body)
	}
	after, err := os.ReadFile(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), `"round-robin"`) || !strings.Contains(string(after), `"own"`) || strings.Contains(string(after), "smart") || strings.Contains(string(after), "fill-first") {
		t.Errorf("the device's config file was changed by its home's settings:\n%s", after)
	}

	if rec := manageCall(t, device.Management(), http.MethodDelete, "/link", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE /link = %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "the device's own routing is back", func() bool {
		return slices.Equal(chainNames(chainsOf(t, device)), []string{"own"})
	})
	s = settingsOf(t, device)
	if s.Routing.Strategy != route.StrategyRoundRobin || len(s.Extensions["acme/mine"].ModelAlias) != 1 || !s.Logs.ToFile {
		t.Errorf("the device's settings after unlinking = %+v, want its own", s)
	}
	if r := chainsOf(t, device); r.Home != "" {
		t.Errorf("GET /chains after unlinking says home %q", r.Home)
	}
	if rec := manageCall(t, device.Management(), http.MethodPatch, "/settings", `{"routing":{"strategy":"fill-first"}}`); rec.Code != http.StatusOK {
		t.Errorf("changing routing after unlinking = %d %s", rec.Code, rec.Body)
	}
}

func TestADeviceRefusesWritesThatChangeWhatItsHomeOwnsWhileLinked(t *testing.T) {
	setTestHome(t)
	home, _ := startCoreWith(t, homeConfig)
	device, _ := startCoreWith(t, deviceConfig)
	homeName := home.node.Status().Name
	if rec := editConfigJSON(t, device, func(m map[string]any) { m["routing"] = map[string]any{"max_attempts": 5} }); rec.Code != http.StatusOK {
		t.Fatalf("PUT /config on the device before linking = %d %s", rec.Code, rec.Body)
	}
	linkCores(t, home, device)
	waitFor(t, "the device routes with the home's settings", func() bool { return device.overlay.Load() != nil })

	if rec := editConfigJSON(t, device, func(m map[string]any) { m["routing"] = map[string]any{"max_attempts": 9} }); rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), homeName) {
		t.Errorf("PUT /config changing routing on the device = %d %s, want 409 conflict naming the home %q", rec.Code, rec.Body, homeName)
	}
	if rec := editConfigJSON(t, device, func(m map[string]any) {}); rec.Code != http.StatusOK {
		t.Errorf("PUT /config with no change on the device = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := manageCall(t, device.Management(), http.MethodPost, "/config/history/1/restore", ""); rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), homeName) {
		t.Errorf("restoring the device's first config revision = %d %s, want 409 conflict naming the home %q", rec.Code, rec.Body, homeName)
	}

	device.overlay.Store(nil)
	if rec := manageCall(t, device.Management(), http.MethodPatch, "/settings", `{"routing":{"strategy":"round-robin"}}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), homeName) {
		t.Errorf("PATCH /settings routing while linked but before the home's settings arrive = %d %s, want 409 naming the home %q", rec.Code, rec.Body, homeName)
	}
}

func TestAHomeAliasWithoutANameIsRefusedBeforeItIsKept(t *testing.T) {
	bad := `{"extensions":{"pluxy/codex":{"model_alias":[{"name":"","alias":"fast"}]}}}`
	if err := checkHomeOwned(json.RawMessage(bad)); err == nil {
		t.Error("checkHomeOwned accepts an alias with no name")
	}
}

func TestRoutingSyncFollowsActiveRoutesThroughFailureAndRecovery(t *testing.T) {
	setTestHome(t)
	home := startRulesCore(t).core
	addChain := func(name string) {
		t.Helper()
		if rec := manageCall(t, home.Management(), http.MethodPut, "/chains/"+name, `{"steps":[{"model":"m"}]}`); rec.Code != http.StatusOK {
			t.Fatal(rec.Code, rec.Body)
		}
	}
	addChain("smart")
	r := startRulesCore(t)
	device := r.core
	if r.chatModel("smart") == http.StatusOK || linkOf(t, home).RoutingSync != nil {
		t.Fatal("home routing before linking")
	}
	linkCores(t, home, device)
	waitFor(t, "home routing is applied", func() bool {
		s := linkOf(t, device).RoutingSync
		return s != nil && s.State == "applied"
	})
	applied := linkOf(t, device).RoutingSync
	if applied.LastAppliedAt == nil || r.chatModel("smart") != http.StatusOK {
		t.Fatalf("no successful application of smart: %+v", applied)
	}
	if err := device.Reload("unrelated reload"); err != nil {
		t.Fatal(err)
	}
	check := func(state string, at *time.Time) {
		t.Helper()
		got := linkOf(t, device).RoutingSync
		if got == nil || got.State != state || got.LastAppliedAt == nil || !got.LastAppliedAt.Equal(*at) {
			t.Fatalf("GET /link: routing_sync = %+v, want %s at %v", got, state, at)
		}
	}
	check("applied", applied.LastAppliedAt)
	sub := device.events.Subscribe([]string{management.EventLinkChanged}, "")
	t.Cleanup(sub.Close)
	await := func(state string) {
		t.Helper()
		awaitChange(t, sub, management.EventLinkChanged, state, func() bool {
			s := linkOf(t, device).RoutingSync
			return s != nil && s.State == state
		})
	}
	home.home.ShareSettings(link.HomeSettings{Config: json.RawMessage(`{"routing":{"max_attempts":-1}}`)})
	await("rejected")
	check("rejected", applied.LastAppliedAt)
	var status struct {
		RoutingSync map[string]json.RawMessage `json:"routing_sync"`
	}
	rec := manageCall(t, device.Management(), http.MethodGet, "/link", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || len(status.RoutingSync) != 2 || status.RoutingSync["state"] == nil || status.RoutingSync["last_applied_at"] == nil {
		t.Fatalf("unexpected routing_sync fields: %v", status.RoutingSync)
	}
	reported := func(home *Core, state string) {
		t.Helper()
		waitFor(t, "GET /devices shows routing "+state, func() bool {
			s := devicesOf(t, home).Devices[0].Status
			return s != nil && s.Current != nil && *s.Current && s.RoutingState == state
		})
		rec := manageCall(t, home.Management(), http.MethodGet, "/devices", "")
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "routing_sync") || strings.Contains(rec.Body.String(), "last_applied_at") {
			t.Fatal("the home must not report the device's local routing history")
		}
	}
	path := device.opts.ConfigPath
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "{")
	addChain("new")
	await("failed")
	check("failed", applied.LastAppliedAt)
	reported(home, "failed")
	if r.chatModel("smart") != http.StatusOK || r.chatModel("new") == http.StatusOK {
		t.Fatal("failed routing replaced the active routes")
	}
	writeTestFile(t, path, string(good))
	if err := device.Reload("fixed local config"); err != nil {
		t.Fatal(err)
	}
	await("applied")
	reported(home, "applied")
	recovered := linkOf(t, device).RoutingSync
	if recovered.LastAppliedAt == nil || !recovered.LastAppliedAt.After(*applied.LastAppliedAt) || r.chatModel("new") != http.StatusOK {
		t.Fatalf("repaired config did not activate new routing: %+v", recovered)
	}
	if rec := manageCall(t, device.Management(), http.MethodDelete, "/link", ""); rec.Code != http.StatusOK || linkOf(t, device).RoutingSync != nil {
		t.Fatalf("unlink: %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "new is gone", func() bool { return r.chatModel("new") != http.StatusOK })
	other, _ := startCoreWith(t, homeConfig)
	device.reloading.Lock()
	defer device.reloading.Unlock()
	linkCores(t, other, device)
	waitFor(t, "the replacement home's settings arrive", func() bool {
		return linkOf(t, device).RoutingSync.State == "applying"
	})
	reported(other, "applying")
	if got := linkOf(t, device); got.Home.CoreID != other.CoreID() || got.RoutingSync.LastAppliedAt != nil {
		t.Fatalf("new home inherited routing history: %+v", got.RoutingSync)
	}
}

func TestRoutingSyncIgnoresCachedRouting(t *testing.T) {
	setTestHome(t)
	device, _ := startCoreWith(t, deviceConfig)
	device = restartLinked(t, device)
	if len(device.Config().Routing.Chains) != 0 {
		t.Fatal("the cached routing did not replace the device's own chain")
	}
	if err := device.Reload("local reload"); err != nil {
		t.Fatal(err)
	}
	if got := linkOf(t, device).RoutingSync; got == nil || got.State != "unknown" || got.LastAppliedAt != nil {
		t.Fatalf("GET /link after starting with cached settings: %+v", got)
	}
	changed := json.RawMessage(`{"routing":{},"extensions":{"acme/one":{"excluded_models":["m-a"]}}}`)
	device.takeHomeSettings(link.HomeSettings{Config: changed})
	if device.matchesRestoredRouting(changed) {
		t.Fatal("the saved model exclusions were confirmed before publication")
	}
	if err := device.Reload("publish the model exclusions"); err != nil {
		t.Fatal(err)
	}
	if !device.matchesRestoredRouting(changed) {
		t.Fatal("the published model exclusions did not match")
	}
}

func TestRoutingSyncTracksTheOverlayPreparedForPublication(t *testing.T) {
	setTestHome(t)
	home, _ := startCoreWith(t, homeConfig)
	device, path := startCoreWith(t, deviceConfig)
	linkCores(t, home, device)
	waitFor(t, "first application", func() bool {
		s := linkOf(t, device).RoutingSync
		return s != nil && s.LastAppliedAt != nil
	})
	first := linkOf(t, device).RoutingSync.LastAppliedAt
	change := func(attempts int) {
		t.Helper()
		rec := manageCall(t, home.Management(), http.MethodPatch, "/settings", fmt.Sprintf(`{"routing":{"max_attempts":%d}}`, attempts))
		if rec.Code != http.StatusOK {
			t.Fatal(rec.Code, rec.Body)
		}
		waitFor(t, "new routing arrived", func() bool {
			o, err := parseHomeOwned(device.node.HomeSettings().Config)
			return err == nil && o.Routing.MaxAttempts == attempts
		})
	}
	device.reloading.Lock()
	defer device.reloading.Unlock()
	settings := device.node.HomeSettings()
	settings.Packages = []link.HomePackage{{ID: "acme/one"}}
	home.home.ShareSettings(settings)
	waitFor(t, "the package list changed", func() bool {
		return slices.Equal(device.node.HomeSettings().Packages, settings.Packages)
	})
	owned, err := parseHomeOwned(settings.Config)
	if err != nil {
		t.Fatal(err)
	}
	owned.Stops = []spendStop{{By: "account", ID: "a", Reset: time.Now().Add(time.Hour)}}
	settings.Config, err = json.Marshal(owned)
	if err != nil {
		t.Fatal(err)
	}
	home.home.ShareSettings(settings)
	waitFor(t, "spending changed", func() bool {
		return strings.Contains(string(device.node.HomeSettings().Config), "spend_stops")
	})
	if got := linkOf(t, device).RoutingSync; got.State != "applied" || !got.LastAppliedAt.Equal(*first) {
		t.Fatalf("package or spending changes started a routing update: %+v", got)
	}
	change(5)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = device.activate(proposal{content: b, pkgs: device.packageState(), save: func(_, _ *snapshot) error {
		change(6)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	published := linkOf(t, device).RoutingSync
	if published.State != "applying" || published.LastAppliedAt == nil || !published.LastAppliedAt.After(*first) || device.Config().Routing.MaxAttempts != 5 {
		t.Fatalf("the earlier routing became active with newer routing pending: %+v", published)
	}
	change(7)
	if err := device.loadConfig("file", true, "local reload"); err != nil {
		t.Fatal(err)
	}
	if got := linkOf(t, device).RoutingSync; got.State != "applied" || !got.LastAppliedAt.After(*published.LastAppliedAt) || device.Config().Routing.MaxAttempts != 7 {
		t.Fatalf("local publication missed the latest routing: %+v", got)
	}
}

func TestRoutingSyncFirstPublicationWhileNewerRoutingFails(t *testing.T) {
	setTestHome(t)
	home, _ := startCoreWith(t, homeConfig)
	device, path := startCoreWith(t, deviceConfig)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		device.reloading.Lock()
		defer device.reloading.Unlock()
		linkCores(t, home, device)
		waitFor(t, "first routing received", func() bool { return !device.node.HomeSettings().Empty() })
		err := device.activate(proposal{content: b, pkgs: device.packageState(), save: func(_, _ *snapshot) error {
			home.home.ShareSettings(link.HomeSettings{Config: json.RawMessage(`{"routing":{"max_attempts":9}}`)})
			waitFor(t, "newer routing received", func() bool {
				o, err := parseHomeOwned(device.node.HomeSettings().Config)
				return err == nil && o.Routing.MaxAttempts == 9
			})
			writeTestFile(t, path, "{")
			return nil
		}})
		if err != nil {
			t.Fatal(err)
		}
	}()
	waitFor(t, "newer routing failed", func() bool { return linkOf(t, device).RoutingSync.State == "failed" })
	got := linkOf(t, device).RoutingSync
	if got.LastAppliedAt == nil || !slices.Equal(chainNames(chainsOf(t, device)), []string{"smart"}) {
		t.Fatalf("first home route is active but its publication is missing: %+v", got)
	}
}

func TestRestartedDeviceConfirmsUnchangedRouting(t *testing.T) {
	setTestHome(t)
	home, _ := startCoreWith(t, homeConfig)
	device, _ := startCoreWith(t, deviceConfig)
	linkCores(t, home, device)
	waitFor(t, "first application", func() bool {
		return linkOf(t, device).RoutingSync.LastAppliedAt != nil
	})
	device.Stop()
	waitFor(t, "device offline", func() bool {
		return !devicesOf(t, home).Devices[0].Online
	})
	restarted, err := Start(device.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Stop)
	var report *management.DeviceStatus
	waitFor(t, "a fresh routing receipt", func() bool {
		report = devicesOf(t, home).Devices[0].Status
		return report != nil && report.RoutingCurrent != nil && *report.RoutingCurrent
	})
	if got := restarted.Status().Active.Revision; got != 1 {
		t.Fatalf("unchanged routing triggered another config revision: %d", got)
	}
	if got := settingsOf(t, restarted); got.Routing.Strategy != "fill-first" || len(got.Extensions["acme/one"].ModelAlias) != 1 {
		t.Fatal("the device did not restore the home's strategy and model names")
	}
	s := linkOf(t, restarted).RoutingSync
	if report.RoutingState != "applied" || s.State != "applied" || s.LastAppliedAt != nil {
		t.Fatalf("after reconnect, active strategy %q, home reports %q, device reports %+v", settingsOf(t, restarted).Routing.Strategy, report.RoutingState, s)
	}
}

func TestHomeRoutingUsesModelRulesFromTheManifestExtension(t *testing.T) {
	setTestHome(t)
	withAlias := func(alias string) *rulesCore {
		return startEchoCore(t, func(doc map[string]any) {
			x := doc["extension"].(map[string]any)
			x["model_alias"] = []route.ModelAlias{{Name: "m", Alias: alias}}
			if alias == "shared" {
				x["excluded_models"] = []string{"limited"}
				doc["extensions"] = map[string]any{echoFakeID: map[string]any{"excluded_models": []string{"m"}}}
			}
		})
	}
	home, device := withAlias("shared"), withAlias("local")
	if home.chatModel("shared") != http.StatusOK || home.chatModel("limited") != http.StatusNotFound ||
		device.chatModel("local") != http.StatusOK {
		t.Fatal("unexpected model rules before linking")
	}
	if got := settingsOf(t, home.core).Extensions[echoFakeID]; len(got.ModelAlias) != 1 || got.ModelAlias[0].Alias != "shared" || !slices.Equal(got.ExcludedModels, []string{"limited"}) {
		t.Fatalf("home reports the wrong manifest rules: %+v", got)
	}
	linkCores(t, home.core, device.core)
	check := func(d *rulesCore) {
		t.Helper()
		waitFor(t, "device confirms home routing", func() bool {
			return linkOf(t, d.core).RoutingSync.State == "applied"
		})
		if shared, local, limited := d.chatModel("shared"), d.chatModel("local"), d.chatModel("limited"); shared != http.StatusOK || local != http.StatusNotFound || limited != http.StatusNotFound {
			t.Errorf("device confirmed home routing but shared=%d local=%d limited=%d", shared, local, limited)
		}
	}
	check(device)
	device.core.Stop()
	restarted, err := Start(device.core.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Stop)
	again := &rulesCore{t: t, core: restarted, handler: server.NewHandler(restarted, restarted.Bindings())}
	check(again)
	if rec := editConfigJSON(t, restarted, func(m map[string]any) {
		delete(m["extension"].(map[string]any), "model_alias")
	}); rec.Code != http.StatusConflict {
		t.Fatalf("editing managed manifest rules on the device returned %d", rec.Code)
	}
	if rec := manageCall(t, home.core.Management(), http.MethodPatch, "/settings", `{"extensions":{"coretest/echo":{"model_alias":[{"name":"m","alias":"renamed"}],"excluded_models":[]}}}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body)
	}
	if home.chatModel("renamed") != http.StatusOK || len(home.core.Config().Extension.ExcludedModels) != 0 {
		t.Fatal("the manifest still uses its previous model rules")
	}
	waitFor(t, "device serves the new alias", func() bool { return again.chatModel("renamed") == http.StatusOK })
	if rec := manageCall(t, home.core.Management(), http.MethodPatch, "/settings", `{"extensions":{"coretest/echo":null}}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body)
	}
	if home.chatModel("m") != http.StatusOK || home.chatModel("renamed") != http.StatusNotFound {
		t.Fatal("resetting model rules left the manifest alias active")
	}
	waitFor(t, "device uses default names", func() bool {
		return again.chatModel("m") == http.StatusOK
	})
	if rec := manageCall(t, restarted.Management(), http.MethodDelete, "/link", ""); rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body)
	}
	waitFor(t, "local manifest alias returns", func() bool { return again.chatModel("local") == http.StatusOK })
	if got := home.core.Config().Extensions[echoFakeID].ExcludedModels; !slices.Equal(got, []string{"m"}) {
		t.Fatalf("editing the manifest rules changed the installed package rules: %v", got)
	}
	if _, ok := settingsOf(t, home.core).Extensions[echoFakeID]; ok {
		t.Fatal("the installed package rules replaced the empty manifest rules")
	}
}
