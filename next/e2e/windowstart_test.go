package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	keeperID           = "pluxy/cache-keeper"
	windowPieceRefresh = 15 * time.Second
)

type windowAccounts struct {
	id, pkg, logOn, logOff string
	reset                  time.Time
}

func newWindowAccounts(t *testing.T, resetIn time.Duration) windowAccounts {
	t.Helper()
	w := newWindowAccount(t, "test/ignition", resetIn)
	w.logOff = filepath.Join(filepath.Dir(w.logOn), "off.log")
	return w
}

func newWindowAccount(t *testing.T, id string, resetIn time.Duration) windowAccounts {
	t.Helper()
	return windowAccounts{id: id, pkg: testPackageID(t, id, "1.0.0"), logOn: filepath.Join(t.TempDir(), "on.log"),
		reset: time.Now().Add(resetIn).Truncate(time.Second)}
}

func (w windowAccounts) extension() map[string]any {
	settings := func(log string) map[string]any {
		return map[string]any{"five_hour_resets_at": w.reset.Unix(), "window_starts": true, "generate_log": log}
	}
	accounts := []any{map[string]any{"id": "on", "settings": settings(w.logOn)}}
	if w.logOff != "" {
		accounts = append(accounts, map[string]any{"id": "off", "settings": settings(w.logOff)})
	}
	return map[string]any{"manifest": filepath.Join(w.pkg, "pluxy-extension.json"), "accounts": accounts}
}

func scaledKeeperEnv(t *testing.T) []string {
	t.Helper()
	return append(append(os.Environ(), testHomeEnv(t.TempDir())...), protocol.EnvTestTimeScale+"="+strconv.Itoa(timeScale))
}

func generateLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

func waitUntil(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: not after %s", what, d)
		}
	}
}

func windowStarts(t *testing.T, base, account string) []protocol.ListItem {
	t.Helper()
	var reply mgmt.PiecesReply
	if code := manage(t, base, http.MethodGet, "/pieces?slot=account.detail&account="+account, nil, &reply); code != http.StatusOK {
		t.Fatalf("GET /pieces?slot=account.detail&account=%s: %d", account, code)
	}
	for _, p := range reply.Pieces {
		if p.Package != keeperID {
			continue
		}
		if p.ID != "window-starts" || p.Shape != "list" || p.Error != nil || p.Bad != "" {
			t.Fatalf("the keeper's account piece is %+v (data %s)", p, p.Data)
		}
		var list protocol.List
		if err := json.Unmarshal(p.Data, &list); err != nil {
			t.Fatal(err)
		}
		return list.Items
	}
	return nil
}

func oneWindow(t *testing.T, base, account string) protocol.ListItem {
	t.Helper()
	items := windowStarts(t, base, account)
	if len(items) != 1 {
		return protocol.ListItem{}
	}
	return items[0]
}

func checkWindowStarted(t *testing.T, base string, w windowAccounts) {
	t.Helper()
	waitUntil(t, "the request that starts the window", time.Until(w.reset)+30*time.Second, func() bool { return len(generateLines(t, w.logOn)) > 0 })
	if fi, err := os.Stat(w.logOn); err != nil || fi.ModTime().Before(w.reset) {
		t.Fatalf("the request came before the reset (%v, %v)", fi.ModTime(), err)
	}
	var it protocol.ListItem
	waitUntil(t, "the window seen started", 60*time.Second, func() bool {
		it = oneWindow(t, base, "on")
		return it.Badge == "Running" && strings.Contains(it.Detail, "last start ")
	})
	if it.Title != "5-hour limit" || it.Tone != protocol.ToneGood || !strings.Contains(it.Detail, "Next start ") || !strings.Contains(it.Detail, " with fake-model") || strings.Contains(it.Detail, "error") {
		t.Fatalf("once started, the piece shows %+v", it)
	}
	if got := generateLines(t, w.logOn); len(got) != 1 {
		t.Fatalf("requests on the account: %v, want one", got)
	}
	if w.logOff != "" {
		if got := generateLines(t, w.logOff); len(got) != 0 {
			t.Fatalf("requests on the account the choices turn off: %v", got)
		}
		if items := windowStarts(t, base, "off"); len(items) != 1 || items[0].Title != "Not in scope" {
			t.Fatalf("the piece for the account the choices turn off: %+v", items)
		}
	}
	var page struct {
		Events []protocol.UsageRecord `json:"events"`
	}
	if code := manage(t, base, http.MethodGet, "/usage/events", nil, &page); code != http.StatusOK {
		t.Fatalf("GET /usage/events: %d", code)
	}
	starts := slices.DeleteFunc(slices.Clone(page.Events), func(e protocol.UsageRecord) bool { return e.Package != keeperID })
	if len(starts) != 1 || starts[0].Account != "on" || starts[0].Model != "fake-model" || starts[0].Provider != w.id ||
		starts[0].Endpoint != "package" || starts[0].KeyID != "" || starts[0].Failed {
		t.Fatalf("the package's usage records: %+v (all: %+v)", starts, page.Events)
	}
}

const windowChoices = `{"extensions": {"test/ignition": {"model": "fake-model"}}, "accounts": {"off": {"enabled": false}}}`

func TestTheCacheKeeperStartsAWindowAfterItsReset(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "cache-keeper")
	w := newWindowAccounts(t, 25*time.Second)
	base, env := secretGuardCore(t, filepath.Join(out, "bundled", "index.json"), w.extension())
	if r := runCLIAgreeing(t, env, "ext", "install", keeperID); r.code != 0 {
		t.Fatalf("installing the cache keeper: %s", r)
	}
	var reply map[string]any
	if code := manage(t, base, http.MethodPatch, "/extensions/pluxy/cache-keeper/config", map[string]any{"values": map[string]any{
		"start_windows": true, "start_hour": 0, "end_hour": 0, "end_grace_minutes": 0, "grace_seconds": 0.5, "hold_seconds": 15,
		"window_choices": windowChoices,
	}}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH the cache keeper's settings: %d %v", code, reply)
	}

	waitUntil(t, "the first reading", windowPieceRefresh+15*time.Second, func() bool { return oneWindow(t, base, "on").Badge != "" })
	if time.Now().Before(w.reset) {
		if it := oneWindow(t, base, "on"); it.Badge != "Running" || it.Title != "5-hour limit" {
			t.Fatalf("before the reset, the piece shows %+v", it)
		}
		if got := generateLines(t, w.logOn); len(got) != 0 {
			t.Fatalf("a request before the reset: %v", got)
		}
	}
	checkWindowStarted(t, base, w)
}

func TestTheCacheKeeperRetriesAFailedStartWhenTheAccountsResetMoves(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "cache-keeper")
	w := newWindowAccounts(t, 3*time.Second)
	base, env := secretGuardCore(t, filepath.Join(out, "bundled", "index.json"), w.extension())
	if r := runCLIAgreeing(t, env, "ext", "install", keeperID); r.code != 0 {
		t.Fatalf("installing the cache keeper: %s", r)
	}
	var reply map[string]any
	if code := manage(t, base, http.MethodPatch, "/extensions/pluxy/cache-keeper/config", map[string]any{"values": map[string]any{
		"start_windows": true, "start_hour": 0, "end_hour": 0, "end_grace_minutes": 0, "grace_seconds": 0.5, "hold_seconds": 15,
		"window_choices": `{"extensions": {"test/ignition": {"model": "cooling"}}, "accounts": {"off": {"enabled": false}}}`,
	}}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH the cache keeper's settings: %d %v", code, reply)
	}
	attempts := func() []protocol.UsageRecord {
		var page struct {
			Events []protocol.UsageRecord `json:"events"`
		}
		if code := manage(t, base, http.MethodGet, "/usage/events", nil, &page); code != http.StatusOK {
			t.Fatalf("GET /usage/events: %d", code)
		}
		return slices.DeleteFunc(page.Events, func(e protocol.UsageRecord) bool { return e.Package != keeperID })
	}
	waitUntil(t, "the first request that starts the window", time.Until(w.reset)+windowPieceRefresh+30*time.Second, func() bool { return len(attempts()) >= 1 })
	waitUntil(t, "a second try once the account's cooling ends, well before the five-minute retry", 90*time.Second, func() bool { return len(attempts()) >= 2 })
	if tried := attempts(); !slices.ContainsFunc(tried, func(e protocol.UsageRecord) bool { return e.Failed }) {
		t.Fatalf("the start requests did not fail: %+v", tried)
	}
	if it := oneWindow(t, base, "on"); !strings.Contains(it.Detail, "used up") {
		t.Fatalf("the piece shows %+v, want the failure the retries are for", it)
	}
}

func ignitionConfig(w windowAccounts) map[string]any {
	return map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing": map[string]any{"strategy": "fill-first", "ignition": map[string]any{
			"enabled": true, "start_hour": 0, "end_hour": 0, "end_grace_ms": 0, "grace_ms": 500, "hold_ms": 15000,
			"extensions": map[string]any{"test/ignition": map[string]any{"model": "fake-model"}},
			"accounts":   map[string]any{"off": map[string]any{"enabled": false}},
		}},
		"extension": w.extension(),
	}
}

func bundledKeeper(t *testing.T) (index, bin string) {
	t.Helper()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "cache-keeper")
	index = filepath.Join(out, "bundled", "index.json")
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return index, buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:]))
}

func keeperInstalledAndOn(t *testing.T, base string) {
	t.Helper()
	pkgs := installedPackages(t, base)
	if i := slices.IndexFunc(pkgs, func(p mgmt.Package) bool { return p.ID == keeperID }); i < 0 || !pkgs[i].Enabled || pkgs[i].Tier != "bundled" {
		t.Fatalf("installed packages: %+v; want the keeper, turned on, from the bundled registry", pkgs)
	}
}

func checkKeeperSettings(t *testing.T, base string, want map[string]string, wantChoices string) {
	t.Helper()
	var settings struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	if code := manage(t, base, http.MethodGet, "/extensions/pluxy/cache-keeper/config", nil, &settings); code != http.StatusOK {
		t.Fatalf("GET the keeper's settings: %d", code)
	}
	for k, v := range want {
		if got := string(settings.Values[k]); got != v {
			t.Errorf("setting %s = %s, want %s", k, got, v)
		}
	}
	var choices string
	if err := json.Unmarshal(settings.Values["window_choices"], &choices); err != nil {
		t.Fatal(err)
	}
	var gotChoices, wantParsed any
	if json.Unmarshal([]byte(choices), &gotChoices) != nil || json.Unmarshal([]byte(wantChoices), &wantParsed) != nil || !jsonEqual(gotChoices, wantParsed) {
		t.Errorf("window_choices = %s, want %s", choices, wantChoices)
	}
}

func TestAnOldConfigsWindowIgnitionMovesIntoTheBundledCacheKeeper(t *testing.T) {
	t.Parallel()
	index, bin := bundledKeeper(t)
	w := newWindowAccounts(t, 4*time.Second)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := ignitionConfig(w)
	cfg["packages"] = map[string]any{"dir": filepath.Join(dir, "packages")}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	base, logs, _, err := startCoreEnv(t, scaledKeeperEnv(t), bin, "-config", cfgPath, "-bundled", index)
	if err != nil {
		t.Fatal(err)
	}

	logs.waitFor(t, "config: routing.ignition is moved into the settings of package pluxy/cache-keeper")
	keeperInstalledAndOn(t, base)
	checkKeeperSettings(t, base, map[string]string{"start_windows": "true", "start_hour": "0", "end_hour": "0", "end_grace_minutes": "0", "grace_seconds": "0.5",
		"hold_seconds": "15", "keep_chats_warm": "false", "retry_minutes": "5"}, windowChoices)
	var file struct {
		Routing map[string]any `json:"routing"`
	}
	waitUntil(t, "routing.ignition removed from the config", 10*time.Second, func() bool {
		b, err := os.ReadFile(cfgPath)
		if err != nil || json.Unmarshal(b, &file) != nil {
			return false
		}
		_, has := file.Routing["ignition"]
		return !has
	})
	if file.Routing["strategy"] != "fill-first" {
		t.Fatalf("the rest of routing changed: %v", file.Routing)
	}
	checkWindowStarted(t, base, w)
}

func TestAnOldConfigsWindowIgnitionThatIsOffIsRemovedAndInstallsNothing(t *testing.T) {
	t.Parallel()
	index, bin := bundledKeeper(t)
	for name, ignition := range map[string]map[string]any{
		"enabled false":   {"enabled": false, "start_hour": 6, "hold_ms": 15000},
		"enabled missing": {"start_hour": 6, "extensions": map[string]any{"test/ignition": map[string]any{"model": "fake-model"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.json")
			b, _ := json.Marshal(map[string]any{
				"listen":         "127.0.0.1:0",
				"client_keys":    []string{clientKey},
				"management_key": managementKeyHash,
				"packages":       map[string]any{"dir": filepath.Join(dir, "packages")},
				"routing":        map[string]any{"strategy": "fill-first", "ignition": ignition},
			})
			if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
				t.Fatal(err)
			}
			base, logs := runCoreBin(t, bin, cfgPath, "-bundled", index)
			logs.waitFor(t, "config: routing.ignition was off, so it is removed from the config; window ignition now comes in package pluxy/cache-keeper")
			var file struct {
				Routing map[string]any `json:"routing"`
			}
			if b, err := os.ReadFile(cfgPath); err != nil || json.Unmarshal(b, &file) != nil {
				t.Fatalf("reading the config back: %v\n%s", err, b)
			}
			if _, has := file.Routing["ignition"]; has || file.Routing["strategy"] != "fill-first" {
				t.Fatalf("routing in the config: %v; want only strategy left", file.Routing)
			}
			if pkgs := installedPackages(t, base); len(pkgs) != 0 {
				t.Fatalf("installed packages: %+v; want none", pkgs)
			}
		})
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestAnOldConfigsWindowIgnitionStaysWithoutABundledCacheKeeper(t *testing.T) {
	t.Parallel()
	w := newWindowAccounts(t, 3*time.Second)
	base, logs := runCoreLogged(t, ignitionConfig(w))
	logs.waitFor(t, "install it with pluxy ext install pluxy/cache-keeper")
	code, b := mcall(t, base, managementKey, http.MethodGet, "/config", nil)
	if code != http.StatusOK || !strings.Contains(string(b), "ignition") {
		t.Fatalf("GET /config: %d %s; want routing.ignition kept", code, b)
	}
	time.Sleep(time.Until(w.reset.Add(3 * time.Second)))
	if got := generateLines(t, w.logOn); len(got) != 0 {
		t.Fatalf("core started a window without the package: %v", got)
	}
	if code, b := mcall(t, base, managementKey, http.MethodGet, "/accounts", nil); code != http.StatusOK || strings.Contains(string(b), `"ignition":`) {
		t.Fatalf("GET /accounts: %d %s", code, b)
	}
	if code, b := mcall(t, base, managementKey, http.MethodPatch, "/settings", map[string]any{"routing": map[string]any{"ignition": map[string]any{"enabled": false}}}); code != http.StatusBadRequest ||
		!strings.Contains(string(b), "pluxy/cache-keeper") || !strings.Contains(string(b), "start_windows") {
		t.Fatalf("PATCH /settings with routing.ignition: %d %s; want it refused, naming the package and its settings", code, b)
	}
}

func cpaLamplighterConfig(port int, packages string, w windowAccounts) []byte {
	return fmt.Appendf(nil, `server:
  host: 127.0.0.1
  port: %d
access:
  api-keys:
    - %q
management:
  secret-key: %q
packages:
  dir: %q
extension:
  manifest: %q
  accounts:
    - id: "on"
      settings:
        five_hour_resets_at: %d
        window_starts: true
        generate_log: %q
plugins:
  enabled: true
  configs:
    lamplighter:
      enabled: true
      ignition:
        enabled: true
        start_hour: 0
        end_hour: 0
        end_grace_minutes: 0
        grace_seconds: 1
        post_success_hold_seconds: 15
      providers:
        claude:
          model: fake-model
        codex:
          ignite: false
`, port, clientKey, managementKey, packages, filepath.Join(w.pkg, "pluxy-extension.json"), w.reset.Unix(), w.logOn)
}

func TestACPAConfigsLamplighterMovesIntoTheBundledCacheKeeperAndTheFileStays(t *testing.T) {
	t.Parallel()
	index, bin := bundledKeeper(t)
	w := newWindowAccount(t, "pluxy/claude", 4*time.Second)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	env := scaledKeeperEnv(t)
	var (
		base    string
		logs    *coreLog
		stop    func()
		written []byte
	)
	for attempt := 1; ; attempt++ {
		written = cpaLamplighterConfig(freePort(t), filepath.Join(dir, "packages"), w)
		if err := os.WriteFile(cfgPath, written, 0o600); err != nil {
			t.Fatal(err)
		}
		var err error
		if base, logs, stop, err = startCoreDir(t, env, "", bin, "-config", cfgPath, "-bundled", index); err == nil {
			break
		}
		if attempt == 5 || !logs.contains("address already in use") {
			t.Fatal(err)
		}
	}
	written = onlyTheKeyHashed(t, written, cfgPath)
	fileStays := func(when string) {
		t.Helper()
		if b, err := os.ReadFile(cfgPath); err != nil || !bytes.Equal(b, written) {
			t.Fatalf("%s, config.yaml changed (%v):\n%s", when, err, b)
		}
	}

	logs.waitFor(t, "config: routing.ignition is moved into the settings of package pluxy/cache-keeper, which now runs window ignition; the config file is left as it is")
	keeperInstalledAndOn(t, base)
	want := map[string]string{"start_windows": "true", "start_hour": "0", "end_hour": "0", "end_grace_minutes": "0", "grace_seconds": "1",
		"hold_seconds": "15", "keep_chats_warm": "false", "retry_minutes": "5"}
	const lampChoices = `{"extensions": {"pluxy/claude": {"enabled": true, "model": "fake-model"}}}`
	checkKeeperSettings(t, base, want, lampChoices)
	checkWindowStarted(t, base, w)
	fileStays("once the window started")

	var reply map[string]any
	if code := manage(t, base, http.MethodPatch, "/extensions/pluxy/cache-keeper/config", map[string]any{"values": map[string]any{"hold_seconds": 20}}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH the cache keeper's settings: %d %v", code, reply)
	}
	stop()

	base, logs, _, err := startCoreDir(t, env, "", bin, "-config", cfgPath, "-bundled", index)
	if err != nil {
		t.Fatal(err)
	}
	logs.waitFor(t, "config: routing.ignition is not read: window ignition is set in the settings of package pluxy/cache-keeper")
	if logs.contains("is moved into the settings") {
		t.Fatal("after the restart, core moved routing.ignition into the package again")
	}
	keeperInstalledAndOn(t, base)
	want["hold_seconds"] = "20"
	checkKeeperSettings(t, base, want, lampChoices)
	fileStays("after the restart")
}

func onlyTheKeyHashed(t *testing.T, written []byte, path string) []byte {
	t.Helper()
	now, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	was, is := strings.Split(string(written), "\n"), strings.Split(string(now), "\n")
	if len(was) != len(is) {
		t.Fatalf("at start, core changed config.yaml beyond the management key:\n%s", now)
	}
	for i := range was {
		if was[i] == is[i] {
			continue
		}
		key, hash, ok := strings.Cut(is[i], "secret-key: ")
		if !ok || !strings.HasPrefix(was[i], key+"secret-key: ") || !strings.HasPrefix(strings.Trim(hash, `"`), "$2a$10$") {
			t.Fatalf("at start, core changed config.yaml beyond the management key: %q became %q", was[i], is[i])
		}
	}
	return now
}
