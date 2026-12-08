package main

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const pulledList = `{"has_more":false,"data":[
 {"type":"model","id":"claude-future-9","max_input_tokens":500000,"max_tokens":90000,"lifecycle":"active","deprecated_at":null,
  "capabilities":{"image_input":{"supported":true},"pdf_input":{"supported":true},"structured_outputs":{"supported":true},
   "thinking":{"supported":true},"effort":{"supported":true,"low":{"supported":true},"medium":{"supported":true},"high":{"supported":true},"xhigh":null,"max":{"supported":true}}}},
 {"type":"model","id":"claude-opus-4-6","max_tokens":64000,"lifecycle":"deprecated","deprecated_at":"2026-10-01T00:00:00Z","retires_at":"2027-04-01T00:00:00Z",
  "capabilities":{"image_input":{"supported":false},"pdf_input":{"supported":false},"structured_outputs":{"supported":false},
   "thinking":{"supported":false},"effort":{"supported":false,"low":{"supported":false},"medium":{"supported":false},"high":{"supported":false},"xhigh":null,"max":{"supported":false}}}},
 {"type":"model","id":"claude-unsaid","capabilities":null,"deprecated_at":"2026-10-01T00:00:00Z"},
 {"type":"model","id":"claude-partly-said","capabilities":{"image_input":{"supported":true},"pdf_input":{"supported":true},"thinking":{"supported":true}}}
]}`

func TestPulledModelListThroughExtension(t *testing.T) {
	srv := claudetest.New(t)
	srv.ModelList = pulledList
	account := func(id string) protocol.Account {
		return protocol.Account{ID: id, Settings: srv.Settings(""), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}}
	}
	pulled, other := account("pulled"), account("other")
	ext := startExtension(t)
	list, lerr := ext.Models(context.Background(), pulled)
	if lerr != nil {
		t.Fatal(lerr)
	}

	got := map[string]*protocol.ModelCapabilities{}
	for _, m := range list.Models {
		got[m.ID] = m.Capabilities
	}
	want := map[string]*protocol.ModelCapabilities{
		"claude-future-9": {Tools: true, StructuredOutput: true, Vision: true, PDF: true, Reasoning: true,
			ReasoningLevels: []string{"low", "medium", "high", "max"}},
		"claude-opus-4-6":    {Tools: true, DeprecatedAt: 1790812800},
		"claude-unsaid":      nil,
		"claude-partly-said": nil,
	}
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Errorf("capabilities = %s\nwant %s", g, w)
	}
	for _, m := range list.Models {
		if m.Native == nil || m.Native.Format != protocol.NativeModelsAnthropic || !m.Native.Valid() {
			t.Errorf("%s: native entry %+v, want Anthropic's own entry", m.ID, m.Native)
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(m.Native.Entry, &entry); err != nil || entry["id"] != m.ID {
			t.Errorf("%s: native entry %s is not the model's own", m.ID, m.Native.Entry)
		}
		if m.ID == "claude-opus-4-6" && (entry["retires_at"] != "2027-04-01T00:00:00Z" || entry["lifecycle"] != "deprecated") {
			t.Errorf("%s: native entry %s lost the lifecycle", m.ID, m.Native.Entry)
		}
	}

	for _, c := range []struct {
		name    string
		account protocol.Account
		model   string
		want    int
	}{
		{"a model only the account's list has", pulled, "claude-future-9", 90000},
		{"the account's list over the built-in one", pulled, "claude-opus-4-6", 64000},
		{"a model the account's list does not have", pulled, "claude-opus-4-7", 128000},
		{"another account, model only in the first's list", other, "claude-future-9", 32000},
	} {
		before := len(srv.Requests())
		evs := events(t, ext.Generate(context.Background(), c.account, chatRequest(c.model, chatText(llm.RoleUser, "Hi", 0))))
		reqs := srv.Requests()
		if len(reqs) != before+1 {
			t.Fatalf("%s: upstream got %d requests, call ended with %+v", c.name, len(reqs)-before, evs[len(evs)-1])
		}
		var sent struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.Unmarshal(reqs[before].Body, &sent); err != nil {
			t.Fatal(err)
		}
		if sent.MaxTokens != c.want {
			t.Errorf("%s: max_tokens = %d, want %d", c.name, sent.MaxTokens, c.want)
		}
	}
}

func TestBuiltinModelsSayNothingInAnthropicsName(t *testing.T) {
	list, err := builtinModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Models) == 0 {
		t.Fatal("the built-in list is empty")
	}
	for _, m := range list.Models {
		var entry map[string]json.RawMessage
		if !m.Native.Valid() || json.Unmarshal(m.Native.Entry, &entry) != nil {
			t.Fatalf("%s: native entry %+v, want an Anthropic entry", m.ID, m.Native)
		}
		if string(entry["id"]) != `"`+m.ID+`"` || string(entry["capabilities"]) != "null" {
			t.Errorf("%s: entry %s, want its id and capabilities null", m.ID, m.Native.Entry)
		}
		deprecated := m.Capabilities != nil && m.Capabilities.DeprecatedAt > 0
		if _, has := entry["deprecated_at"]; has != deprecated {
			t.Errorf("%s: entry %s, deprecated in the built-in list: %v", m.ID, m.Native.Entry, deprecated)
		}
	}
}

func TestUnknownOutputLimitRereadsTheAccountsList(t *testing.T) {
	srv := claudetest.New(t)
	srv.ModelList = pulledList
	account := protocol.Account{ID: "restarted", Settings: srv.Settings(""), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}}
	ext := startExtension(t)
	sentMaxTokens := func(model string) int {
		t.Helper()
		before := len(srv.Requests())
		events(t, ext.Generate(context.Background(), account, chatRequest(model, chatText(llm.RoleUser, "Hi", 0))))
		var sent struct {
			MaxTokens int `json:"max_tokens"`
		}
		if reqs := srv.Requests(); len(reqs) != before+1 || json.Unmarshal(reqs[before].Body, &sent) != nil {
			t.Fatalf("upstream got %d requests", len(reqs)-before)
		}
		return sent.MaxTokens
	}

	if got := sentMaxTokens("claude-opus-4-6"); got != 128000 || srv.ModelRequests() != 0 {
		t.Errorf("a built-in model before any list read: max_tokens %d, %d list reads; want 128000 and none", got, srv.ModelRequests())
	}
	if got := sentMaxTokens("claude-future-9"); got != 32000 {
		t.Errorf("a model only the unread list has: max_tokens %d, want the default 32000 while the list is read", got)
	}
	for deadline := time.Now().Add(10 * time.Second); srv.ModelRequests() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the account's list was not read after a model with no known output limit")
		}
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if got := sentMaxTokens("claude-future-9"); got == 90000 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("after the list read: max_tokens %d, want the listed 90000", got)
		}
	}
	if n := srv.ModelRequests(); n != 1 {
		t.Errorf("the list was read %d times, want once", n)
	}
}
