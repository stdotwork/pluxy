package core

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
	wantCode(t, e, llm.CodeNotFound, `account "`+c.state.PublicID("q")+`" only shows its quota`)
}

func TestThePooledQuotaLeavesOutQuotaOnlyAccounts(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		ext["accounts"] = append(ext["accounts"].([]any), map[string]any{"id": "q", "quota_only": true, "models": []string{"m"},
			"credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-quota-only-1"}})
	})
	installFolder(t, r.core, packageFolder(t, quotaManifest), false)
	num := func(v float64) *float64 { return &v }
	r.core.state.NoteQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", Label: "5 hours", UsedPercent: num(10)}}}, time.Now(), time.Now())
	r.core.state.NoteQuota("q", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", Label: "5 hours", UsedPercent: num(90)}}}, time.Now(), time.Now())

	pool := corePieceData[protocol.Meters](t, readPiecesReply(t, r.core, "slot=home.card").Pieces[0])
	want := []protocol.Meter{{Label: "Echo · 5 hours", UsedPercent: num(10)}}
	if !reflect.DeepEqual(pool.Items, want) {
		t.Errorf("the pool = %s, want %s", mustJSON(t, pool.Items), mustJSON(t, want))
	}
}

func TestTheTestRequestIsRefusedForAQuotaOnlyAccount(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		ext["accounts"] = append(ext["accounts"].([]any), map[string]any{"id": "q", "quota_only": true, "models": []string{"m"},
			"credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-quota-only-1"}})
	})
	rec := manageCall(t, r.core.Management(), http.MethodPost, "/accounts/q/test", `{"model": "m"}`)
	var body management.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusBadRequest || body.Error.Code != "invalid_request" || body.Error.Message != `account "q" only shows its quota and takes no requests` {
		t.Errorf("POST /accounts/q/test: %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, r.core.Management(), http.MethodPost, "/accounts/a/test", `{"model": "m"}`); rec.Code != http.StatusOK {
		t.Errorf("POST /accounts/a/test: %d %s", rec.Code, rec.Body)
	}
}
