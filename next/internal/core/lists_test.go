package core

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestAKeptModelListBelongsToOneAccountShape(t *testing.T) {
	base := route.Account{ID: "a", Extension: "x/y", Settings: json.RawMessage(`{"base_url":"https://one","tier":1}`)}
	owner := listOwner{fingerprint: "sha256:one", registration: "reg-1"}
	same := base
	same.Settings = json.RawMessage(`{ "tier": 1, "base_url": "https://one" }`)
	if listKey(owner, &base) != listKey(owner, &same) {
		t.Error("the same settings written in another order gave another key")
	}
	accountChanges := map[string]func(*route.Account){
		"extension": func(a *route.Account) { a.Extension = "x/z" },
		"settings":  func(a *route.Account) { a.Settings = json.RawMessage(`{"base_url":"https://two","tier":1}`) },
		"proxy":     func(a *route.Account) { a.ProxyURL = "http://127.0.0.1:3128" },
		"headers":   func(a *route.Account) { a.Headers = map[string]string{"X-Tenant": "b"} },
	}
	for name, change := range accountChanges {
		other := base
		change(&other)
		if listKey(owner, &base) == listKey(owner, &other) {
			t.Errorf("another %s gave the same key", name)
		}
	}
	ownerChanges := map[string]listOwner{
		"package fingerprint": {fingerprint: "sha256:two", registration: "reg-1"},
		"sign-in":             {fingerprint: "sha256:one", registration: "reg-2"},
		"credential":          {fingerprint: "sha256:one", registration: "reg-1", credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k2"}},
	}
	for name, other := range ownerChanges {
		if listKey(owner, &base) == listKey(other, &base) {
			t.Errorf("another %s gave the same key", name)
		}
	}
}
