package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestEditConfigAccountRefusesAnAccountReadBeforeAReload(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) {
		acct := doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)
		acct["settings"] = map[string]any{"api_key": "fake-old-key"}
	})
	read := r.core.Config()

	path := r.core.opts.ConfigPath
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "fake-old-key", "fake-new-key", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.core.reload(false, "test: hand edit"); err != nil {
		t.Fatal(err)
	}
	if r.core.Config() == read {
		t.Fatal("the edit was not loaded")
	}

	fields := map[string]json.RawMessage{"settings": json.RawMessage(`{"api_key":"fake-old-key","base_url":"https://gw.example/v1"}`)}
	rec := httptest.NewRecorder()
	if r.core.editConfigAccount(rec, read, "a", fields) {
		t.Fatal("the edit went through on an account read before the reload")
	}
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"conflict"`) {
		t.Fatalf("reply %d %s, want 409 conflict", rec.Code, rec.Body)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "fake-new-key") || strings.Contains(string(got), "fake-old-key") || strings.Contains(string(got), "gw.example") {
		t.Fatalf("the file was changed: %s", got)
	}

	rec = httptest.NewRecorder()
	if !r.core.editConfigAccount(rec, r.core.Config(), "a", map[string]json.RawMessage{"settings": json.RawMessage(`{"api_key":"fake-new-key","base_url":"https://gw.example/v1"}`)}) {
		t.Fatalf("the edit on a current read was refused: %d %s", rec.Code, rec.Body)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "gw.example") || !strings.Contains(string(got), "fake-new-key") {
		t.Fatalf("the file after a current edit: %s", got)
	}
}
