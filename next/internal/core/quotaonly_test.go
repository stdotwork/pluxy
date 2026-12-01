package core

import (
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestHostCallsSeeAQuotaOnlyAccountAndNeverGenerateOnIt(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		ext["accounts"] = append(ext["accounts"].([]any), map[string]any{"id": "q", "quota_only": true, "priority": 5, "models": []string{"m"},
			"credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-quota-only-1"}})
	})
	c := r.core
	list := mustHost[protocol.HostAccounts](t, c, echoFakeID, protocol.HostAccountsList, nil)
	quotaOnly := map[string]bool{}
	for _, a := range list.Accounts {
		quotaOnly[a.ID] = a.QuotaOnly
	}
	if len(quotaOnly) != 2 || !quotaOnly["q"] || quotaOnly["a"] {
		t.Fatalf("accounts.list = %+v, want q alone quota_only", list.Accounts)
	}
	for range 3 {
		if got := mustHost[protocol.Generated](t, c, statePackage, protocol.HostGenerate, generateCall("m", "")); got.Account != "a" {
			t.Fatalf("generate went to %q, want a", got.Account)
		}
	}
	_, e := hostCall[protocol.Generated](t, c, statePackage, protocol.HostGenerate, generateCall("m", "q"))
	wantCode(t, e, llm.CodeNotFound, `account "q" only shows its quota`)
}
