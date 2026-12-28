package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestAConfigAccountHidesTheStoredAccountItHolds(t *testing.T) {
	now := time.Now().UTC()
	r := startEchoCoreAfter(t, func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		ext["accounts"] = append(ext["accounts"].([]any),
			map[string]any{"id": "Work", "models": []string{"m"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-work123456"}},
			map[string]any{"id": "other", "models": []string{"m"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-other12345"}},
		)
	}, func(configPath string) {
		dir := filepath.Join(filepath.Dir(configPath), "credentials")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"work", "kept", "other"} {
			b, err := json.Marshal(cred.Record{Format: cred.RecordFormat, ID: id, Extension: echoFakeID, State: cred.StateActive,
				Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-fake-" + id + "123456"}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, id+".json"), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	})
	var ids []string
	for _, a := range r.core.routed(r.core.cur.Load(), time.Now()) {
		ids = append(ids, a.ID)
	}
	for _, want := range []string{"Work", "other", "kept"} {
		if !slices.Contains(ids, want) {
			t.Errorf("routed accounts = %v, want %q among them", ids, want)
		}
	}
	if slices.Contains(ids, "work") {
		t.Errorf("routed accounts = %v: the stored account %q is routed beside the config's %q", ids, "work", "Work")
	}

	var listed []string
	for _, a := range r.core.Management().Views() {
		listed = append(listed, a.Source+":"+a.ID)
	}
	if want := []string{"config:a", "config:Work", "config:other", "login:kept", "login:work"}; !slices.Equal(listed, want) {
		t.Errorf("listed accounts = %v, want %v", listed, want)
	}
}
