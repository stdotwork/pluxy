package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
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
