package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/extconfig"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func keeperSchema(t *testing.T) *extconfig.Schema {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "extensions", "cache-keeper", "pluxy-extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID     string `json:"id"`
		Config struct {
			Schema json.RawMessage `json:"schema"`
		} `json:"config"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != settingsMovedToPackages[0].pkg {
		t.Fatalf("the keeper's manifest is %s, the table names %s", m.ID, settingsMovedToPackages[0].pkg)
	}
	s, err := extconfig.Parse(m.Config.Schema)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMovedWindowSettingsMapOntoTheKeepersSettings(t *testing.T) {
	m := settingsMovedToPackages[0]
	if m.key() != "routing.ignition" {
		t.Fatalf("the first moved setting is %s", m.key())
	}
	var old map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{"enabled": true, "start_hour": 6, "end_hour": 21, "end_grace_ms": 1800000, "grace_ms": 2500,
		"retry_ms": 1000, "backoff_multiplier": 2.5, "max_failures": 4, "hold_ms": 90000, "unknown_key": 1,
		"extensions": {"pluxy/claude": {}, "pluxy/antigravity": {"model": "gemini-3-flash", "windows": {"gemini_models_five_hour": ""}}},
		"accounts": {"k1": {"enabled": false}}}`), &old); err != nil {
		t.Fatal(err)
	}
	got, err := m.mapped(old)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"start_windows": "true", "start_hour": "6", "end_hour": "21", "end_grace_minutes": "30", "grace_seconds": "2.5",
		"retry_minutes": "0.016666666666666666", "backoff_multiplier": "2.5", "max_failures": "4", "hold_seconds": "90",
	}
	for k, v := range want {
		if string(got[k]) != v {
			t.Errorf("%s = %s, want %s", k, got[k], v)
		}
	}
	var choices string
	if err := json.Unmarshal(got["window_choices"], &choices); err != nil {
		t.Fatal(err)
	}
	var back struct {
		Extensions map[string]struct {
			Model   string            `json:"model"`
			Windows map[string]string `json:"windows"`
		} `json:"extensions"`
		Accounts map[string]struct {
			Enabled *bool `json:"enabled"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(choices), &back); err != nil || len(back.Extensions) != 2 || back.Extensions["pluxy/antigravity"].Model != "gemini-3-flash" ||
		len(back.Extensions["pluxy/antigravity"].Windows) != 1 || back.Accounts["k1"].Enabled == nil || *back.Accounts["k1"].Enabled {
		t.Fatalf("window_choices = %s (%v)", choices, err)
	}
	if len(got) != len(want)+1 {
		t.Errorf("mapped %d settings, want %d: %v", len(got), len(want)+1, got)
	}
	for k, v := range m.fresh {
		got[k] = v
	}
	if _, err := keeperSchema(t).Merge(extconfig.Stored{}, got); err != nil {
		t.Fatalf("the keeper refuses the moved settings: %v", err)
	}
}

func TestMovedSettingsWithOnlyTheSwitchKeepTheOldScope(t *testing.T) {
	got, err := settingsMovedToPackages[0].mapped(map[string]json.RawMessage{"enabled": json.RawMessage("true"), "grace_ms": json.RawMessage("null")})
	if err != nil {
		t.Fatal(err)
	}
	if string(got["start_windows"]) != "true" || string(got["window_choices"]) != `"{}"` || len(got) != 2 {
		t.Fatalf("mapped = %v; want start_windows and an empty but given window_choices", got)
	}
	if _, err := settingsMovedToPackages[0].mapped(map[string]json.RawMessage{"grace_ms": json.RawMessage(`"soon"`)}); err == nil {
		t.Fatal("a grace_ms that is not a number was mapped")
	}
}

func TestEveryMovedSettingIsOneOfThePackagesSettings(t *testing.T) {
	s := keeperSchema(t)
	for _, name := range settingsMovedToPackages[0].settingNames() {
		if _, ok := s.Field(name); !ok {
			t.Errorf("the keeper has no setting %s", name)
		}
	}
	for name := range settingsMovedToPackages[0].fresh {
		if _, ok := s.Field(name); !ok {
			t.Errorf("the keeper has no setting %s", name)
		}
	}
}

func TestMovedInFindsAMovedKeyInASettingsPatch(t *testing.T) {
	for body, want := range map[string]bool{
		`{"routing":{"ignition":{"enabled":true}}}`: true,
		`{"routing":{"ignition":null}}`:             true,
		`{"routing":{"strategy":"fill-first"}}`:     false,
		`{"routing":null}`:                          false,
		`{"proxy_url":"http://127.0.0.1:1"}`:        false,
		`{bad`:                                      false,
		`{"routing":5}`:                             false,
		`[]`:                                        false,
	} {
		m, found := movedIn([]byte(body))
		if found != want {
			t.Errorf("%s: found %v, want %v", body, found, want)
		}
		if found && (!strings.Contains(m.refusal(), "pluxy/cache-keeper") || !strings.Contains(m.refusal(), "start_windows") ||
			!strings.Contains(m.refusal(), "PATCH /extensions/pluxy/cache-keeper/config")) {
			t.Errorf("the refusal does not name the package and its settings: %s", m.refusal())
		}
	}
	if !slices.Contains(settingsMovedToPackages[0].settingNames(), "window_choices") {
		t.Error("window_choices is not among the moved settings")
	}
}

func TestPatchSettingsRefusesAMovedKeyOnlyWhenTheBodyNamesIt(t *testing.T) {
	h, _ := startManagementCore(t, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	for body, want := range map[string]string{
		`{"routing":{"ignition":{"enabled":true}}}`: "routing.ignition moved out of core into package pluxy/cache-keeper",
		`{bad`:                             "send the settings as one JSON object",
		`{"routing":5}`:                    "",
		`{"token_count_estimate":false} x`: "send the settings as one JSON object",
	} {
		rec := manageCall(t, h, http.MethodPatch, "/settings", body)
		if rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" {
			t.Errorf("PATCH /settings %s = %d (%s), want 400 invalid_request", body, rec.Code, rec.Body)
			continue
		}
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("PATCH /settings %s = %s, want a message with %q", body, rec.Body, want)
		}
		if strings.Contains(rec.Body.String(), "moved out of core") != strings.Contains(want, "moved out of core") {
			t.Errorf("PATCH /settings %s = %s: the moved-setting message is wrong for this body", body, rec.Body)
		}
	}
}

func keeperFolder(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "extensions", "cache-keeper", "pluxy-extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return programPackageWith(t, map[string]any{"id": settingsMovedToPackages[0].pkg, "title": "Keeper settings", "config": m["config"]})
}

type movingKeeper struct {
	c    *Core
	path string
	pkg  string
}

func newMovingKeeper(t *testing.T, installed, enabled bool, stored map[string]any) movingKeeper {
	t.Helper()
	return startMovingKeeper(t, true, installed, enabled, stored)
}

func newMovingKeeperWithItsLoop(t *testing.T, installed, enabled bool, stored map[string]any) movingKeeper {
	t.Helper()
	return startMovingKeeper(t, false, installed, enabled, stored)
}

func startMovingKeeper(t *testing.T, holdLoop, installed, enabled bool, stored map[string]any) movingKeeper {
	t.Helper()
	dir := t.TempDir()
	c := trialCore(t, dir)
	k := movingKeeper{c: c, path: filepath.Join(dir, "config.json"), pkg: settingsMovedToPackages[0].pkg}
	if holdLoop {
		c.moved.moving.Lock()
		t.Cleanup(c.moved.moving.Unlock)
	}
	if !installed {
		return k
	}
	installFolder(t, c, keeperFolder(t), false)
	if !enabled {
		if _, err := c.SetEnabled(k.pkg, false); err != nil {
			t.Fatal(err)
		}
	}
	if len(stored) > 0 {
		values := extconfig.Values{}
		for name, v := range stored {
			values[name] = json.RawMessage(mustJSON(t, v))
		}
		if _, err := c.ChangeSettings(k.pkg, values); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

func (k movingKeeper) writeIgnition(t *testing.T, ignition any) {
	t.Helper()
	b, err := os.ReadFile(k.path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	doc["routing"] = map[string]any{"strategy": "fill-first", "ignition": ignition}
	if err := os.WriteFile(k.path, []byte(mustJSON(t, doc)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (k movingKeeper) ignition(t *testing.T) (json.RawMessage, bool) {
	t.Helper()
	b, err := os.ReadFile(k.path)
	if err != nil {
		t.Fatal(err)
	}
	return valueAt(b, []string{"routing", "ignition"})
}

func (k movingKeeper) settings(t *testing.T) extconfig.Values {
	t.Helper()
	s, err := k.c.settings.Load(k.pkg)
	if err != nil {
		t.Fatal(err)
	}
	return s.Values
}

func TestAnOldIgnitionThatIsOffKeepsAnInstalledKeepersWindowsOff(t *testing.T) {
	for name, tc := range map[string]struct {
		installed bool
		stored    map[string]any
		want      string
	}{
		"installed, no window settings":  {installed: true, want: "false"},
		"installed, start_windows set":   {installed: true, stored: map[string]any{"start_windows": true}, want: "true"},
		"installed, other settings only": {installed: true, stored: map[string]any{"max_chats": 8}, want: "false"},
		"not installed":                  {},
	} {
		t.Run(name, func(t *testing.T) {
			k := newMovingKeeper(t, tc.installed, true, tc.stored)
			k.writeIgnition(t, map[string]any{"enabled": false, "start_hour": 6})
			k.c.moveSettingsHeld(context.Background())
			if raw, left := k.ignition(t); left {
				t.Fatalf("routing.ignition stays in the config: %s", raw)
			}
			if !tc.installed {
				if _, ok := k.c.cur.Load().pkgs[k.pkg]; ok {
					t.Fatal("the move installed the package")
				}
				return
			}
			got := k.settings(t)
			if string(got["start_windows"]) != tc.want {
				t.Fatalf("start_windows = %s, want %s (settings %v)", got["start_windows"], tc.want, got)
			}
			if _, ok := got["start_hour"]; ok {
				t.Fatalf("an old ignition that is off moved its hours: %v", got)
			}
		})
	}
}

func TestAMovedIgnitionTurnsChatWarmingOffOnlyInAKeeperItStarted(t *testing.T) {
	for name, tc := range map[string]struct {
		enabled bool
		want    string
	}{
		"installed and on":  {enabled: true, want: ""},
		"installed and off": {enabled: false, want: "false"},
	} {
		t.Run(name, func(t *testing.T) {
			k := newMovingKeeper(t, true, tc.enabled, nil)
			k.writeIgnition(t, map[string]any{"enabled": true, "start_hour": 6})
			k.c.moveSettingsHeld(context.Background())
			if raw, left := k.ignition(t); left {
				t.Fatalf("routing.ignition stays in the config: %s", raw)
			}
			got := k.settings(t)
			if string(got["start_windows"]) != "true" || string(got["start_hour"]) != "6" || string(got["keep_chats_warm"]) != tc.want {
				t.Fatalf("settings %s; want start_windows true, start_hour 6 and keep_chats_warm %q", mustJSON(t, got), tc.want)
			}
		})
	}
}

func TestAMoveWhoseSettingsWriteFailsLeavesTheKeeperOffAndTurnsChatWarmingOffNextTime(t *testing.T) {
	k := newMovingKeeper(t, true, false, nil)
	k.writeIgnition(t, map[string]any{"enabled": true, "start_hour": 6})
	publisher := filepath.Join(k.c.pkgDir, ".settings", strings.Split(k.pkg, "/")[0])
	if err := os.MkdirAll(publisher, 0o700); err != nil {
		t.Fatal(err)
	}
	unlock := testenv.LockFolder(t, publisher)
	k.c.moveSettingsHeld(context.Background())
	unlock()
	if p := k.c.cur.Load().pkgs[k.pkg]; p.Enabled {
		t.Fatal("the package was turned on although its settings could not be written")
	}
	if _, left := k.ignition(t); !left {
		t.Fatal("routing.ignition left the config although the move failed")
	}
	k.c.moveSettingsHeld(context.Background())
	if p := k.c.cur.Load().pkgs[k.pkg]; !p.Enabled {
		t.Fatal("the next load did not turn the package on")
	}
	if got := k.settings(t); string(got["keep_chats_warm"]) != "false" || string(got["start_windows"]) != "true" {
		t.Fatalf("settings after the next load %s; want keep_chats_warm false and start_windows true", mustJSON(t, got))
	}
}

func TestAnIgnitionChangedWhileItIsMovedStaysAndMovesNextTime(t *testing.T) {
	k := newMovingKeeper(t, true, true, nil)
	k.writeIgnition(t, map[string]any{"enabled": true, "start_hour": 9})
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	m := settingsMovedToPackages[0]
	if err := k.c.moveSetting(context.Background(), m, json.RawMessage(`{"enabled": true, "start_hour": 6}`), false, "read before the edit"); err != nil && !errors.Is(err, errMoveWaits) {
		t.Fatal(err)
	}
	raw, left := k.ignition(t)
	var now struct {
		StartHour int `json:"start_hour"`
	}
	if !left || json.Unmarshal(raw, &now) != nil || now.StartHour != 9 {
		t.Fatalf("routing.ignition after the move: %s (left %v); want the edit kept", raw, left)
	}
	if got := k.settings(t); len(got) != 0 {
		t.Fatalf("the move wrote the old values: %s", mustJSON(t, got))
	}
	if !strings.Contains(logged.String(), "config: routing.ignition changed while it was being moved") {
		t.Fatalf("logged %q", logged.String())
	}
	k.c.moveSettingsHeld(context.Background())
	if raw, left := k.ignition(t); left {
		t.Fatalf("the next load left routing.ignition: %s", raw)
	}
	if got := k.settings(t); string(got["start_windows"]) != "true" || string(got["start_hour"]) != "9" {
		t.Fatalf("after the next load, settings %s; want the edited start_hour 9", mustJSON(t, got))
	}
}

func TestAnIgnitionEditedAfterTheMovedSettingsAreWrittenStaysAndTheSettingsArePutBack(t *testing.T) {
	k := newMovingKeeper(t, true, true, map[string]any{"end_hour": 20})
	k.writeIgnition(t, map[string]any{"enabled": true, "start_hour": 6})
	edited := false
	k.c.settingsRead = func() {
		if !edited {
			edited = true
			k.writeIgnition(t, map[string]any{"enabled": true, "start_hour": 9})
		}
	}
	k.c.moveSettingsHeld(context.Background())
	k.c.settingsRead = nil
	if raw, left := k.ignition(t); !left || !strings.Contains(string(raw), `"start_hour":9`) {
		t.Fatalf("routing.ignition after an edit made while it moved: %s (left %v); want the edit kept", raw, left)
	}
	if got := mustJSON(t, k.settings(t)); got != `{"end_hour":20}` {
		t.Fatalf("settings %s; want only end_hour 20, the moved values put back", got)
	}
	k.c.moveSettingsHeld(context.Background())
	if got := k.settings(t); string(got["start_windows"]) != "true" || string(got["start_hour"]) != "9" {
		t.Fatalf("after the next load, settings %s; want start_windows true and the edited start_hour 9", mustJSON(t, got))
	}
}

func TestAMovedIgnitionKeepsSettingsChangedAfterItReadThem(t *testing.T) {
	m := settingsMovedToPackages[0]
	values := extconfig.Values{"start_windows": json.RawMessage("true"), "start_hour": json.RawMessage("6"), "end_hour": json.RawMessage("21")}

	k := newMovingKeeper(t, true, true, map[string]any{"end_hour": 20})
	read := k.settings(t)
	if _, err := k.c.ChangeSettings(k.pkg, extconfig.Values{"start_hour": json.RawMessage("9"), "max_chats": json.RawMessage("8")}); err != nil {
		t.Fatal(err)
	}
	if _, merged, err := k.c.mergeMovedSettings(m, read, values); err != nil || !merged {
		t.Fatalf("merged %v, %v", merged, err)
	}
	if got := mustJSON(t, k.settings(t)); got != `{"end_hour":21,"max_chats":8,"start_hour":9,"start_windows":true}` {
		t.Fatalf("settings %s; want start_hour 9 kept, set after the read, and the rest moved", got)
	}

	k = newMovingKeeper(t, true, true, nil)
	read = k.settings(t)
	if _, err := k.c.ChangeSettings(k.pkg, extconfig.Values{"start_windows": json.RawMessage("false")}); err != nil {
		t.Fatal(err)
	}
	if _, merged, err := k.c.mergeMovedSettings(m, read, values); err != nil || merged {
		t.Fatalf("merged %v, %v; want nothing written over window settings set after the read", merged, err)
	}
	if got := mustJSON(t, k.settings(t)); got != `{"start_windows":false}` {
		t.Fatalf("settings %s", got)
	}
}

func TestOldChoicesTooLongForThePackageStayInTheConfig(t *testing.T) {
	k := newMovingKeeper(t, true, false, nil)
	accounts := map[string]any{}
	for i := range 200 {
		accounts[fmt.Sprintf("an-account-with-a-long-name-%03d", i)] = map[string]any{"enabled": false}
	}
	k.writeIgnition(t, map[string]any{"enabled": true, "start_hour": 6, "accounts": accounts})
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	k.c.moveSettingsHeld(context.Background())
	k.c.moveSettingsHeld(context.Background())
	if _, left := k.ignition(t); !left {
		t.Fatal("routing.ignition was removed from the config")
	}
	if got := k.settings(t); len(got) != 0 {
		t.Fatalf("settings %s; want none written", mustJSON(t, got))
	}
	if k.c.cur.Load().pkgs[k.pkg].Enabled {
		t.Fatal("the move turned the package on")
	}
	const want = "config: routing.ignition is kept and not moved: its extensions and accounts are"
	if n := strings.Count(logged.String(), want); n != 1 || !strings.Contains(logged.String(), "shorten them, or set the settings of package pluxy/cache-keeper by hand") {
		t.Fatalf("logged %d times: %q", n, logged.String())
	}
}

func TestCoreStopsWhileAMoveIsBetweenItsSettingsAndTheConfig(t *testing.T) {
	k := newMovingKeeperWithItsLoop(t, true, false, nil)
	k.writeIgnition(t, map[string]any{"enabled": true, "start_hour": 6})
	inMove, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	k.c.settingsMu.Lock()
	k.c.settingsRead = func() {
		once.Do(func() {
			close(inMove)
			<-resume
		})
	}
	k.c.settingsMu.Unlock()
	k.c.pokeMovedSettings()
	<-inMove
	stopped := make(chan struct{})
	go func() {
		k.c.Stop()
		close(stopped)
	}()
	<-k.c.bgCtx.Done()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if !k.c.reloading.TryLock() {
			break
		}
		k.c.reloading.Unlock()
	}
	close(resume)
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("core did not stop while a move of routing.ignition was on its way to write the config")
	}
}
