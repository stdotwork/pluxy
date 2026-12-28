package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	mgmt "github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestAccountListQuotaFreshness(t *testing.T) {
	store, err := cred.Open(cred.FileBackend{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	creds := cred.NewManager(store, signInProvider{}, cred.Options{})
	t.Cleanup(creds.Close)
	cfg := &Config{Extension: ExtensionConfig{ID: "test/sign-in", Accounts: []route.Account{{ID: "one", Extension: "test/sign-in"}}}}
	now := time.Now()
	for _, tc := range []struct {
		name              string
		age, reset, valid time.Duration
	}{
		{"latest", 30 * time.Second, time.Hour, 90 * time.Second},
		{"old", 3 * time.Minute, time.Hour, 0},
		{"settling", 90 * time.Second, -50 * time.Second, 10 * time.Second},
		{"reset", 90 * time.Second, -80 * time.Second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := route.NewState()
			at := now.Add(-tc.age)
			state.NoteQuota("one", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five", ResetsAt: now.Add(tc.reset).Unix()}}}, at, at)
			m := NewManagement(func() *Config { return cfg }, creds, state)
			rec := httptest.NewRecorder()
			m.list(rec, httptest.NewRequest(http.MethodGet, "/accounts", nil))
			var reply mgmt.AccountsReply
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || len(reply.Accounts) != 1 || reply.Accounts[0].Quota == nil {
				t.Fatalf("account list: %d %s", rec.Code, rec.Body)
			}
			got := time.Duration(reply.Accounts[0].Quota.FreshForMS) * time.Millisecond
			if got < 0 || got > tc.valid || tc.valid-got > 2*time.Second {
				t.Fatalf("quota fresh for %s, want about %s", got, tc.valid)
			}
		})
	}
}

func TestPatchConfigAccountFields(t *testing.T) {
	two := 2
	cfg := &Config{Extensions: map[string]ExtensionConfig{"pluxy/claude": {ID: "pluxy/claude", Accounts: []route.Account{{
		ID:       "claude-api-key-1",
		Models:   []route.ModelEntry{{Name: "claude-x"}},
		Priority: 1,
		Weight:   &two,
		ProxyURL: "http://user:fake-proxy-pass@proxy.example:3128",
		Headers:  map[string]string{"X-Gateway-Key": "fake-gateway-key-1", "X-Team": "a"},
		Settings: json.RawMessage(`{"base_url":"https://gw.example/v1","api_key":"fake-settings-key"}`),
	}}}}}
	var wrote []map[string]json.RawMessage
	m := NewManagement(func() *Config { return cfg }, nil, route.NewState())
	m.Redactor = configdoc.NewRedactor()
	m.ReadsOnlyQuota = func(ext string) bool { return ext == "pluxy/reader" }
	m.EditConfigAccount = func(w http.ResponseWriter, read *Config, id string, fields map[string]json.RawMessage) *Config {
		wrote = append(wrote, fields)
		return read
	}
	patch := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, "/accounts/claude-api-key-1", strings.NewReader(body))
		req.SetPathValue("id", "claude-api-key-1")
		rec := httptest.NewRecorder()
		m.patch(rec, req)
		return rec
	}
	view, _ := m.View("claude-api-key-1")
	if strings.Contains(view.ProxyURL, "fake-proxy-pass") || strings.Contains(view.Headers["X-Gateway-Key"], "fake-gateway-key-1") {
		t.Fatalf("the view shows a secret: %s %v", view.ProxyURL, view.Headers)
	}
	if strings.Contains(string(view.Settings), "fake-settings-key") || !strings.Contains(string(view.Settings), "gw.example") {
		t.Fatalf("a config account's settings are shown with their secrets hidden, got %s", view.Settings)
	}
	if view.EditInFile != "" {
		t.Fatalf("edit_in_file = %q on a JSON config", view.EditInFile)
	}

	wrote = nil
	rec := patch(`{"priority": 5, "weight": 2, "models": ["claude-x", {"name": "claude-y", "alias": "y"}], "excluded_models": ["*-mini"], "prefix": null}`)
	if rec.Code != http.StatusOK || len(wrote) != 1 {
		t.Fatalf("PATCH: %d %s, writes %v", rec.Code, rec.Body, wrote)
	}
	got := map[string]string{}
	for k, v := range wrote[0] {
		got[k] = string(v)
	}
	want := map[string]string{"priority": "5", "models": `["claude-x",{"name":"claude-y","alias":"y"}]`, "excluded_models": `["*-mini"]`}
	if mustJSON(got) != mustJSON(want) {
		t.Errorf("written fields %v, want %v (an unchanged value is not written)", got, want)
	}

	wrote = nil
	if rec := patch(`{"spend_paid_usage": true}`); rec.Code != http.StatusOK || len(wrote) != 1 || string(wrote[0]["spend_paid_usage"]) != "true" {
		t.Errorf("PATCH spend_paid_usage: %d %s, writes %v", rec.Code, rec.Body, wrote)
	}

	wrote = nil
	shownSettings := strings.Replace(string(view.Settings), "gw.example/v1", "gw.example/v2", 1)
	rec = patch(`{"proxy_url": ` + mustJSON(view.ProxyURL) + `, "headers": {"X-Gateway-Key": ` + mustJSON(view.Headers["X-Gateway-Key"]) + `, "X-Team": "b"}, "settings": ` + shownSettings + `}`)
	if rec.Code != http.StatusOK || len(wrote) != 1 {
		t.Fatalf("PATCH with redacted secrets: %d %s, writes %v", rec.Code, rec.Body, wrote)
	}
	if _, sent := wrote[0]["proxy_url"]; sent {
		t.Errorf("the proxy URL sent back redacted is unchanged and not written, got %s", wrote[0]["proxy_url"])
	}
	if h := string(wrote[0]["headers"]); !strings.Contains(h, "fake-gateway-key-1") || !strings.Contains(h, `"X-Team":"b"`) {
		t.Errorf("headers keep their secret and take the change, got %s", h)
	}
	if s := string(wrote[0]["settings"]); !strings.Contains(s, "fake-settings-key") || !strings.Contains(s, "gw.example/v2") {
		t.Errorf("settings keep their secret and take the change, got %s", s)
	}

	wrote = nil
	moved := strings.Replace(string(view.Settings), "gw.example", "gw2.example", 1)
	for name, body := range map[string]string{
		"settings kept":        `{"headers": ` + mustJSON(view.Headers) + `, "settings": ` + moved + `}`,
		"headers kept":         `{"headers": ` + mustJSON(view.Headers) + `, "settings": {"base_url": "https://gw2.example/v1", "api_key": "fake-settings-key-2"}}`,
		"headers not sent":     `{"settings": {"base_url": "https://gw2.example/v1", "api_key": "fake-settings-key-2"}}`,
		"settings not sent":    `{"headers": {"X-Gateway-Key": "fake-gateway-key-2"}, "proxy_url": "http://proxy2.example:3128"}`,
		"only the proxy moved": `{"proxy_url": "http://elsewhere.example:3128"}`,
	} {
		rec := patch(body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "do not go with it") {
			t.Errorf("PATCH moving the address, %s: %d %s, want 400 saying the secrets do not go with it", name, rec.Code, rec.Body)
		}
	}
	if len(wrote) != 0 {
		t.Errorf("a refused move wrote %v", wrote)
	}
	rec = patch(`{"proxy_url": "http://proxy2.example:3128", "headers": {"X-Gateway-Key": "fake-gateway-key-2"}, "settings": {"base_url": "https://gw2.example/v1", "api_key": "fake-settings-key-2"}}`)
	if rec.Code != http.StatusOK || len(wrote) != 1 {
		t.Fatalf("PATCH moving the address with its secrets written out: %d %s, writes %v", rec.Code, rec.Body, wrote)
	}
	if s := string(wrote[0]["settings"]); !strings.Contains(s, "fake-settings-key-2") || !strings.Contains(s, "gw2.example") {
		t.Errorf("settings take the new address and secret, got %s", s)
	}

	wrote = nil
	if rec := patch(`{"headers": null, "settings": null}`); rec.Code != http.StatusOK || len(wrote) != 1 || wrote[0]["headers"] != nil || wrote[0]["settings"] != nil {
		t.Errorf("null removes the field: %d %s, writes %v", rec.Code, rec.Body, wrote)
	}

	wrote = nil
	for body, code := range map[string]int{
		`{"label": "Mine"}`:                   http.StatusConflict,
		`{"credential": {"kind": "api_key"}}`: http.StatusBadRequest,
		`{"id": "other"}`:                     http.StatusBadRequest,
		`{"max_concurrency": -1}`:             http.StatusBadRequest,
		`{"proxy_url": "ftp://x"}`:            http.StatusBadRequest,
		`{"model_alias": [{"name": "a"}]}`:    http.StatusBadRequest,
		`{"settings": [1]}`:                   http.StatusBadRequest,
		`{"priority": "high"}`:                http.StatusBadRequest,
	} {
		if rec := patch(body); rec.Code != code {
			t.Errorf("PATCH %s: %d %s, want %d", body, rec.Code, rec.Body, code)
		}
	}
	if rec := patch(`{"priority": "high"}`); !strings.Contains(rec.Body.String(), `"priority: must be a whole number, not text"`) {
		t.Errorf("PATCH priority high: %s, want the field and the kind it takes", rec.Body)
	}
	if len(wrote) != 0 {
		t.Errorf("a refused PATCH wrote %v", wrote)
	}

	wrote = nil
	if rec := patch(`{"priority": 1}`); rec.Code != http.StatusOK || len(wrote) != 0 {
		t.Errorf("a PATCH that changes nothing: %d %s, writes %v", rec.Code, rec.Body, wrote)
	}

	m.ConfigFileOnly = func() string { return "it is in config.yaml" }
	if v, _ := m.View("claude-api-key-1"); v.EditInFile != "it is in config.yaml" {
		t.Errorf("edit_in_file = %q", v.EditInFile)
	}
	if rec := patch(`{"priority": 3}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "it is in config.yaml") || len(wrote) != 0 {
		t.Errorf("PATCH when the file cannot be written here: %d %s", rec.Code, rec.Body)
	}
}

func TestPatchConfigAccountQuotaReader(t *testing.T) {
	cfg := &Config{Extensions: map[string]ExtensionConfig{"pluxy/reader": {ID: "pluxy/reader", Accounts: []route.Account{{ID: "r"}}}}}
	m := NewManagement(func() *Config { return cfg }, nil, route.NewState())
	m.ReadsOnlyQuota = func(ext string) bool { return ext == "pluxy/reader" }
	m.EditConfigAccount = func(http.ResponseWriter, *Config, string, map[string]json.RawMessage) *Config {
		t.Error("nothing is written")
		return nil
	}
	req := httptest.NewRequest(http.MethodPatch, "/accounts/r", strings.NewReader(`{"quota_only": false}`))
	req.SetPathValue("id", "r")
	rec := httptest.NewRecorder()
	m.patch(rec, req)
	var e mgmt.ErrorBody
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if rec.Code != http.StatusBadRequest || !strings.Contains(e.Error.Message, "only reads quota") {
		t.Errorf("quota_only false on a quota reader's account: %d %s", rec.Code, rec.Body)
	}
}
