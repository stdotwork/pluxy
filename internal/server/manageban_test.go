package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	mgmt "github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type singleEventStream struct {
	ev llm.Event
}

func (s *singleEventStream) Next() llm.Event { return s.ev }
func (s *singleEventStream) Close()          {}

func TestPatchConfigAccountUnban(t *testing.T) {
	cfg := &Config{
		Extension: ExtensionConfig{
			ID: "ext",
			Accounts: []route.Account{
				{ID: "cfg-acct", Extension: "ext"},
			},
		},
	}
	state := route.NewState()
	attempt := func(_ context.Context, _ string, _ protocol.Account, _ llm.Request) route.Stream {
		return &singleEventStream{ev: llm.Event{
			Type:  llm.EventError,
			Error: &llm.Error{Code: llm.CodeAccountClosed, Status: 400, Retryable: true, Scope: llm.ScopeCredential, Message: "This organization has been disabled."},
		}}
	}
	r, err := route.New(route.Config{}, cfg.Accounts(), attempt, state)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s := r.Generate(context.Background(), route.Request{LLM: llm.Request{Model: "m"}})
		for ev := s.Next(); !ev.Terminal(); ev = s.Next() {
		}
		s.Close()
	}
	if !state.IsBanned("cfg-acct") {
		t.Fatal("cfg-acct was not banned by account_closed")
	}

	m := NewManagement(func() *Config { return cfg }, nil, state)

	for _, body := range []string{
		`{"disabled": true}`,
		`{"disabled": false, "priority": 2}`,
		`{"priority": 2}`,
	} {
		req := httptest.NewRequest(http.MethodPatch, "/accounts/cfg-acct", strings.NewReader(body))
		req.SetPathValue("id", "cfg-acct")
		rec := httptest.NewRecorder()
		m.patch(rec, req)
		if rec.Code != http.StatusConflict {
			t.Errorf("PATCH %s on cfg-acct: status = %d, want 409 (%s)", body, rec.Code, rec.Body.String())
		}
	}

	m.TurnOff = func(string, cred.Switch, func(cred.Switch) error) (cred.Switch, error) {
		return cred.Switch{}, errors.New("disk full")
	}
	req := httptest.NewRequest(http.MethodPatch, "/accounts/cfg-acct", strings.NewReader(`{"disabled": false}`))
	req.SetPathValue("id", "cfg-acct")
	rec := httptest.NewRecorder()
	m.patch(rec, req)
	if rec.Code != http.StatusInternalServerError || !state.IsBanned("cfg-acct") {
		t.Fatalf("PATCH disabled:false that cannot be saved: %d %s, banned=%v, want 500 and still banned", rec.Code, rec.Body, state.IsBanned("cfg-acct"))
	}
	m.TurnOff = nil

	req = httptest.NewRequest(http.MethodPatch, "/accounts/cfg-acct", strings.NewReader(`{"disabled": false}`))
	req.SetPathValue("id", "cfg-acct")
	rec = httptest.NewRecorder()
	m.patch(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH disabled:false on cfg-acct: status = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var reply mgmt.AccountReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Account.Health.State != mgmt.HealthOK || state.IsBanned("cfg-acct") {
		t.Fatalf("after PATCH disabled:false: account=%+v isBanned=%v, want ok and unbanned", reply.Account.Health, state.IsBanned("cfg-acct"))
	}
}

func TestPatchConfigAccountTurnOffAndOn(t *testing.T) {
	cfg := &Config{Extension: ExtensionConfig{ID: "ext", Accounts: []route.Account{{ID: "cfg-acct", Extension: "ext"}}}}
	state := route.NewState()
	off := map[string]bool{}
	m := NewManagement(func() *Config { return cfg }, nil, state)
	m.TurnedOff = func(id string) cred.Switch { return cred.Switch{Off: off[id]} }
	m.TurnOff = func(id string, v cred.Switch, _ func(cred.Switch) error) (cred.Switch, error) {
		off[id] = v.Off
		return v, nil
	}
	patch := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, "/accounts/cfg-acct", strings.NewReader(body))
		req.SetPathValue("id", "cfg-acct")
		rec := httptest.NewRecorder()
		m.patch(rec, req)
		return rec
	}
	account := func(rec *httptest.ResponseRecorder) mgmt.Account {
		t.Helper()
		var reply mgmt.AccountReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		return reply.Account
	}

	rec := patch(`{"disabled": true}`)
	if a := account(rec); rec.Code != http.StatusOK || !off["cfg-acct"] || !a.Disabled || a.Health.State != mgmt.HealthDisabled {
		t.Fatalf("PATCH disabled:true: %d %s, off=%v", rec.Code, rec.Body, off)
	}
	if v, _ := m.View("cfg-acct"); !v.Disabled || v.Health.State != mgmt.HealthDisabled || v.Source != "config" {
		t.Fatalf("GET shows %+v, health %+v", v, v.Health)
	}
	for body, want := range map[string]int{
		`{"disabled": true, "priority": 2}`: http.StatusConflict,
		`{"priority": 2}`:                   http.StatusConflict,
		`{"disabled": null}`:                http.StatusBadRequest,
		`{"disabled": "yes"}`:               http.StatusBadRequest,
		`{}`:                                http.StatusBadRequest,
	} {
		if rec := patch(body); rec.Code != want || !off["cfg-acct"] {
			t.Errorf("PATCH %s with no way to write the config: %d %s, want %d and the account left as it was", body, rec.Code, rec.Body, want)
		}
	}
	rec = patch(`{"disabled": false}`)
	if a := account(rec); rec.Code != http.StatusOK || off["cfg-acct"] || a.Disabled || a.Health.State != mgmt.HealthOK {
		t.Fatalf("PATCH disabled:false: %d %s, off=%v", rec.Code, rec.Body, off)
	}

	m.TurnOff = func(string, cred.Switch, func(cred.Switch) error) (cred.Switch, error) {
		return cred.Switch{}, errors.New("disk full")
	}
	if rec := patch(`{"disabled": true}`); rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "disk full") {
		t.Fatalf("PATCH when the change cannot be saved: %d %s, want 500 with the reason", rec.Code, rec.Body)
	}
}

func TestAnAccountWhoseExtensionDoesNotRunIsNoProvider(t *testing.T) {
	cfg := &Config{Extension: ExtensionConfig{ID: "ext", Accounts: []route.Account{{ID: "cfg-acct", Extension: "ext"}}}}
	m := NewManagement(func() *Config { return cfg }, nil, route.NewState())
	var asked []bool
	m.ProviderGap = func(extension string, lent bool) (string, string) {
		asked = append(asked, lent)
		if extension != "ext" {
			t.Errorf("asked about extension %q, want ext", extension)
		}
		return "the ext extension that serves this account is not installed on this pluxy", route.ActionInstallExtension
	}
	v, ok := m.View("cfg-acct")
	if !ok || v.Health.State != mgmt.HealthNoProvider || v.Health.Action != route.ActionInstallExtension || !strings.Contains(v.Health.Why, "not installed") {
		t.Fatalf("view = %+v, want no_provider with install_extension and why", v.Health)
	}
	if len(asked) != 1 || asked[0] {
		t.Errorf("the gap was asked for lent = %v, want once for an account that is not lent", asked)
	}
	m.TurnedOff = func(string) cred.Switch { return cred.Switch{Off: true} }
	if v, _ := m.View("cfg-acct"); v.Health.State != mgmt.HealthDisabled {
		t.Errorf("a turned-off account shows %q, want disabled", v.Health.State)
	}
}
