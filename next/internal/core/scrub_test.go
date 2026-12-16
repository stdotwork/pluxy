package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestLogsServeLinesWithKeysRemovedAndTheProvidersWordsKept(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","logs":{"to_file":true}}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	_, _ = c.logs.Write([]byte("2026/12/03 10:00:00 auth: Incorrect API key provided: sk-proj-Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z. You can find your key at the provider's page.\n"))

	rec := manageCall(t, c.Management(), http.MethodGet, "/logs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /logs = %d (%s)", rec.Code, rec.Body)
	}
	var body struct {
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	served := strings.Join(body.Lines, "\n")
	if strings.Contains(served, "Ab3dEf6h") {
		t.Errorf("served lines %q hold the key", served)
	}
	if !strings.Contains(served, "Incorrect API key provided: [redacted]") {
		t.Errorf("served lines %q lost the provider's words", served)
	}
}

func TestHostNotifyKeepsNoTokenInTheNotificationOrItsEvent(t *testing.T) {
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	installProgram(t, c.Core, programPackage(t))
	sub := c.Events().Subscribe([]string{management.EventNotification}, "")
	defer sub.Close()

	const jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0LXVzZXIifQ.c2lnbmF0dXJlLXZhbHVlLTAxMjM0NTY3"
	mustHost[protocol.Notified](t, c.Core, statePackage, protocol.HostNotify, protocol.Notify{
		Title: "Refused Bearer " + jwt,
		Body:  "OAuth token has expired for Bearer " + jwt,
		Tone:  protocol.ToneWarn,
	})
	note, ev := awaitEvent[management.Notification](t, sub, management.EventNotification)
	if note.Title != "Refused Bearer [redacted]" || note.Body != "OAuth token has expired for Bearer [redacted]" {
		t.Errorf("notification title %q body %q", note.Title, note.Body)
	}
	if strings.Contains(string(ev.Data), "eyJhbGci") || strings.Contains(string(ev.Data), "c2lnbmF0") {
		t.Errorf("event data %s holds the token", ev.Data)
	}
	kept := c.Notifications()
	if len(kept) != 1 || kept[0].Title != note.Title || kept[0].Body != note.Body {
		t.Errorf("kept notifications %+v, want the one the event carried", kept)
	}
}

func TestLoadedRoutingStateLosesTheAccountsOwnKeyInViewAndFile(t *testing.T) {
	const key = "Qx7Rv2Lm9Tz4Wp8Ys3"
	var routingPath string
	r := startEchoCoreAfter(t, func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		ext["accounts"].([]any)[0].(map[string]any)["credential"] = map[string]any{"kind": "api_key", "api_key": key}
	}, func(configPath string) {
		routingPath = filepath.Join(StateDir(configPath), routingFile)
		if err := os.MkdirAll(filepath.Dir(routingPath), 0o700); err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC()
		next := at.Add(time.Hour)
		doc := routingDoc{V: routingVersion, Bans: []route.SavedBan{{
			Account: "a", Class: "provider", Why: "key " + key + " was refused", At: at, NextCheck: &next, Since: &at,
			Error: &route.SavedError{Code: llm.CodeAccountClosed, Message: "key " + key + " was refused", At: &at},
		}}}
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(routingPath, b, 0o600); err != nil {
			t.Fatal(err)
		}
	})
	rec := manageCall(t, r.core.Management(), http.MethodGet, "/accounts", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /accounts = %d (%s)", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "Qx7Rv2Lm") {
		t.Errorf("GET /accounts holds the account's key: %s", rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "was refused") {
		t.Errorf("GET /accounts lost the ban's words: %s", rec.Body)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		b, err := private.ReadFile(routingPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "Qx7Rv2Lm") {
			if !strings.Contains(string(b), "was refused") {
				t.Errorf("saved routing state lost the ban: %s", b)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("saved routing state still holds the key: %s", b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
