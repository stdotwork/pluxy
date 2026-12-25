package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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

func TestAnUpstreamErrorThatQuotesAClientKeyIsKeptAndServedWithoutIt(t *testing.T) {
	const key = "HYSQT4KJWMXO2RBNDV7EPLZC5U"
	logged := captureCoreLog(t)
	r := startEchoCore(t, func(doc map[string]any) {
		doc["client_keys"] = []string{"fake-client-key-1", key, "7351", "none", "test"}
		account := doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)
		account["models"] = []string{"quoting"}
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"quoting","messages":[{"role":"user","content":"my settings file says `+key+` here"}]}`))
	req.Header.Set("Authorization", "Bearer fake-client-key-1")
	req.Header.Set("Content-Type", "application/json")
	reply := httptest.NewRecorder()
	r.handler.ServeHTTP(reply, req)
	if reply.Code != http.StatusTooManyRequests {
		t.Fatalf("chat = %d %s", reply.Code, reply.Body)
	}

	served := func(path string) string {
		return manageCall(t, r.core.Management(), http.MethodGet, path, "").Body.String()
	}
	for where, text := range map[string]string{
		"core's log":        logged.String(),
		"the client reply":  reply.Body.String(),
		"GET /usage/events": served("/usage/events"),
		"GET /usage/export": served("/usage/export"),
		"GET /accounts":     served("/accounts"),
	} {
		if strings.Contains(text, key) {
			t.Errorf("%s holds the client key: %s", where, text)
		}
		if !strings.Contains(text, "my settings file says [redacted] here") || !strings.Contains(text, "7351 tokens ") || !strings.Contains(text, " 1000 maximum for model test: ") {
			t.Errorf("%s lost the provider's words: %s", where, text)
		}
	}

	g, release := r.core.Acquire()
	defer release()
	s := g.Attempt(t.Context(), echoFakeID, protocol.Account{ID: "a"}, llm.Request{Model: "quoting", Items: []llm.Item{{Type: llm.ItemMessage, Role: "user", Content: []llm.Part{{Type: "text", Text: key}}}}})
	defer s.Close()
	ev := s.Next()
	if ev.Error == nil {
		t.Fatalf("event = %+v, want the upstream's error", ev)
	}
	raw := string(ev.Error.Raw)
	if strings.Contains(raw, key) || !strings.Contains(raw, "[redacted]") || !strings.Contains(raw, `"type":"none"`) || !strings.Contains(raw, `"code":7351`) || !strings.Contains(raw, "model test cannot read") {
		t.Errorf("raw error = %s, want it without the client key and otherwise as written", raw)
	}
}

func TestErrorsKeepWordsThatAreAlsoAShortKeyInTheConfig(t *testing.T) {
	cfg := &server.Config{ClientKeys: []string{"opencode", "your-api-key-1", "0a1b2c3d4e5f6071"},
		Extensions: map[string]server.ExtensionConfig{"acme/local": {Accounts: []server.Account{{ID: "a",
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "localhost"},
			Headers:    map[string]string{"X-Gateway-Token": "claude-code"}},
			{ID: "b", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "QWERTYASDFGHZXCVBN"}}}}}}
	e := newErrorSecrets(configSecrets(cfg, "", func(string) *protocol.CredentialShape { return nil }))
	const ordinary = "beta claude-code-20250219 refused by opencode.ai through localhost:11434, see your-api-key-1"
	if got := errorText(e, ordinary); got != ordinary {
		t.Errorf("short keys changed the error: %q", got)
	}
	if got := errorText(e, "keys 0a1b2c3d4e5f6071 and QWERTYASDFGHZXCVBN"); got != "keys [redacted] and [redacted]" {
		t.Errorf("long keys stay in the error: %q", got)
	}
}

func errorText(e *errorSecrets, message string) string {
	return e.clean(llm.Event{Type: llm.EventError, Error: &llm.Error{Message: message}}).Error.Message
}

func TestAKeyThatTheLimitOnAnUpstreamsMessageCutsIsGoneToo(t *testing.T) {
	const key = "HYSQT4KJWMXO2RBNDV7EPLZC5U"
	e := newErrorSecrets([]*protocol.Credential{{Kind: protocol.CredentialAPIKey, APIKey: key}})
	for _, seen := range []int{4, 5, 13, 25} {
		before := strings.Repeat("x ", (sdk.MaxUpstreamText-seen)/2) + strings.Repeat("y", (sdk.MaxUpstreamText-seen)%2)
		said := sdk.UpstreamText(before + key + " and more text")
		if !strings.HasSuffix(said, key[:seen]+"…") {
			t.Fatalf("the message ends in %q, want it cut after %d characters of the key", said[len(said)-40:], seen)
		}
		if got := errorText(e, said); !strings.HasSuffix(got, "[redacted]…") || strings.Contains(got, key[:4]) {
			t.Errorf("with %d characters of the key the message ends in %q, want them gone", seen, got[len(got)-40:])
		}
	}
	if got := errorText(e, "HYS… and HYSTERIA… stay"); got != "HYS… and HYSTERIA… stay" {
		t.Errorf("words that are no start of the key changed: %q", got)
	}
}

func TestALongKeyWithAShortPartIsGoneFromErrorsAsAWhole(t *testing.T) {
	for _, key := range []string{"alice:0123456789ab", "team-laptop:K8dh3kd9fk2l", "pluxy$K8dh3kd9fk2l", "K8dh3kd9fk2lQQ=abcd"} {
		e := newErrorSecrets([]*protocol.Credential{{Kind: protocol.CredentialAPIKey, APIKey: key}})
		raw, _ := json.Marshal(map[string]string{"message": "cannot read " + key + " here"})
		ev := e.clean(llm.Event{Type: llm.EventError, Error: &llm.Error{Message: "cannot read " + key + " by alice abcd", Raw: raw}})
		if ev.Error.Message != "cannot read [redacted] by alice abcd" || string(ev.Error.Raw) != `{"message":"cannot read [redacted] here"}` {
			t.Errorf("%s: message %q, raw %s; want the key gone and its short parts left alone", key, ev.Error.Message, ev.Error.Raw)
		}
	}
}
