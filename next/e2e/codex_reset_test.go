package e2e

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func codexResetCore(t *testing.T, srv *codextest.Server) string {
	t.Helper()
	return runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "chatgpt", "models": []string{"gpt-6.1-sol"},
				"settings": map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text"),
					"data": map[string]any{"id_token": codextest.IDToken(), "account_id": codextest.AccountID}},
			}},
		},
	})
}

func TestCodexUseResetThroughCore(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	srv.SetResetCredits(codextest.ResetCredit{ID: "c1", Status: "available", Title: "Weekend reset"}, codextest.ResetCredit{ID: "c2", Status: "available"})
	base := codexResetCore(t, srv)

	var quota mgmt.QuotaReply
	if code := manage(t, base, "GET", "/accounts/chatgpt/quota", nil, &quota); code != http.StatusOK || len(quota.Quota.Resets) != 2 {
		t.Fatalf("quota: status %d, %+v, want two resets", code, quota.Quota)
	}

	srv.RefuseResponses = true
	resp := postPath(t, context.Background(), base, "/v1/responses", clientKey, `{"model":"gpt-6.1-sol","input":"hi"}`)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	srv.RefuseResponses = false
	cooldowns := func() ([]mgmt.Account, int) {
		var listed mgmt.AccountsReply
		manage(t, base, "GET", "/accounts", nil, &listed)
		if len(listed.Accounts) != 1 {
			t.Fatalf("accounts = %+v, want one", listed.Accounts)
		}
		return listed.Accounts, len(listed.Accounts[0].Cooldowns)
	}
	if accounts, n := cooldowns(); n == 0 {
		t.Fatalf("accounts = %+v, want the refused request to leave a cooldown", accounts)
	}
	if n := srv.ConsumeCalls(); n != 0 {
		t.Fatalf("consume calls = %d before anyone asked, want 0: routing and quota reads never spend a reset", n)
	}

	var used mgmt.UseResetReply
	if code := manage(t, base, "POST", "/accounts/chatgpt/resets/use", map[string]any{"reset": "c1"}, &used); code != http.StatusOK {
		t.Fatalf("use: status %d, %+v", code, used)
	}
	if used.Outcome != "used" || used.Message != "limits reset: 2" || len(used.RequestID) < 8 || used.Quota == nil || len(used.Quota.Quota.Resets) != 1 || used.Quota.Quota.Resets[0].ID != "c2" {
		t.Errorf("reply = %+v, want used with a request id and a quota showing only c2", used)
	}
	if n := srv.ConsumeCalls(); n != 1 {
		t.Errorf("consume calls = %d, want exactly 1", n)
	}
	if accounts, n := cooldowns(); n != 0 {
		t.Errorf("cooldowns = %+v, want them cleared after the reset", accounts[0].Cooldowns)
	}

	var again mgmt.UseResetReply
	manage(t, base, "POST", "/accounts/chatgpt/resets/use", map[string]any{"reset": "c2", "request_id": used.RequestID}, &again)
	if again.Outcome != "already_used" || len(again.Quota.Quota.Resets) != 1 {
		t.Errorf("same request id again = %+v, want already_used and nothing more spent", again)
	}
}

func TestCodexUseResetRefusals(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	srv.SetResetCredits(codextest.ResetCredit{ID: "c1", Status: "available"})
	base := codexResetCore(t, srv)
	var out map[string]any
	for name, tc := range map[string]struct {
		path string
		body any
		want int
	}{
		"no reset":       {"/accounts/chatgpt/resets/use", map[string]any{}, http.StatusBadRequest},
		"bad request id": {"/accounts/chatgpt/resets/use", map[string]any{"reset": "c1", "request_id": "short"}, http.StatusBadRequest},
		"unknown":        {"/accounts/nobody/resets/use", map[string]any{"reset": "c1"}, http.StatusNotFound},
	} {
		if code := manage(t, base, "POST", tc.path, tc.body, &out); code != tc.want {
			t.Errorf("%s: status %d, want %d", name, code, tc.want)
		}
	}
	var used mgmt.UseResetReply
	if code := manage(t, base, "POST", "/accounts/chatgpt/resets/use", map[string]any{"reset": "gone"}, &used); code != http.StatusOK || used.Outcome != "unavailable" {
		t.Errorf("a reset the provider does not have: status %d, %+v, want 200 unavailable", code, used)
	}
	if n := srv.ConsumeCalls(); n != 1 {
		t.Errorf("consume calls = %d, want 1: the refused calls reached no provider", n)
	}
}

func TestCodexUseResetBusy(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	srv.SetResetCredits(codextest.ResetCredit{ID: "c1", Status: "available"})
	base := codexResetCore(t, srv)
	started, release := srv.BlockConsume()
	defer release()
	var wg sync.WaitGroup
	var first mgmt.UseResetReply
	var firstCode int
	wg.Add(1)
	go func() {
		defer wg.Done()
		firstCode = manage(t, base, "POST", "/accounts/chatgpt/resets/use", map[string]any{"reset": "c1"}, &first)
	}()
	select {
	case <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("the first call never reached the provider")
	}
	var busy map[string]any
	if code := manage(t, base, "POST", "/accounts/chatgpt/resets/use", map[string]any{"reset": "c1"}, &busy); code != http.StatusConflict {
		t.Errorf("a second call while one runs: status %d, %v, want 409", code, busy)
	} else if e, _ := busy["error"].(map[string]any); e["code"] != "busy" {
		t.Errorf("error = %v, want code busy", busy)
	}
	release()
	wg.Wait()
	if firstCode != http.StatusOK || first.Outcome != "used" || srv.ConsumeCalls() != 1 {
		t.Errorf("first call: status %d, %+v, consume calls %d, want 200 used and one call", firstCode, first, srv.ConsumeCalls())
	}
}

func TestUseResetOnAnExtensionWithoutIt(t *testing.T) {
	t.Parallel()
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "plain",
				"models":     []string{"gpt-test"},
				"settings":   map[string]any{"base_url": "http://127.0.0.1:1/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	var out map[string]any
	if code := manage(t, base, "POST", "/accounts/plain/resets/use", map[string]any{"reset": "c1"}, &out); code != http.StatusUnprocessableEntity {
		t.Errorf("status %d, %v, want 422", code, out)
	} else if e, _ := out["error"].(map[string]any); e["code"] != "unsupported" {
		t.Errorf("error = %v, want code unsupported", out)
	}
}
