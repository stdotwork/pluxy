package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/extconfig"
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
		`{"proxy-url":"http://127.0.0.1:1"}`:        false,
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
