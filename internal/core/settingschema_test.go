package core

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

var updateSchemaFixture = flag.Bool("update-settings-schema", false, "rewrite the panel's copy of the settings schema")

func TestPanelTestsUseTheSettingsSchemaCoreServes(t *testing.T) {
	want, err := json.MarshalIndent(settingsSchema(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	path := filepath.Join("..", "..", "ui", "tests", "fixtures", "settings-schema.json")
	if *updateSchemaFixture {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	var gotValue, wantValue any
	if err == nil {
		err = json.Unmarshal(got, &gotValue)
	}
	_ = json.Unmarshal(want, &wantValue)
	if err != nil || !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("%s is not the schema GET /settings/schema serves (%v); rewrite it with: go test ./internal/core -run TestPanelTestsUseTheSettingsSchemaCoreServes -args -update-settings-schema", path, err)
	}
}
