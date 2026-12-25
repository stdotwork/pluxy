package e2e

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func answer404(w http.ResponseWriter, message, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	io.WriteString(w, `{"error":{"message":"`+message+`","type":"invalid_request_error","code":`+code+`}}`)
}

func TestA404ForTheRequestLeavesItsAccountInUse(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, body []byte) {
		if strings.Contains(string(body), "rs_123") {
			answer404(w, "Item with id 'rs_123' not found.", "null")
			return
		}
		okReply(w)
	}
	base := startExplainCore(t, u, nil, explainAccount{id: "acct-a", key: "sk-a"})
	bad := `{"model":"gpt-test","messages":[{"role":"user","content":"rs_123"}]}`
	if status, body := clientPost(t, base, "/v1/chat/completions", bad, nil); status != http.StatusNotFound || !strings.Contains(body, "rs_123") {
		t.Fatalf("the request that names a missing item: %d %s, want the upstream's 404", status, body)
	}
	if status, body := clientPost(t, base, "/v1/chat/completions", plainBody, nil); status != http.StatusOK {
		t.Errorf("another request on the same account and model: %d %s, want 200", status, body)
	}
}

func TestAModelAnAccountLacksIsShownAndATestBringsItBack(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	var has atomic.Bool
	u.respond = func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		if !has.Load() {
			answer404(w, "The model `gpt-test` does not exist", `"model_not_found"`)
			return
		}
		okReply(w)
	}
	base := startExplainCore(t, u, nil, explainAccount{id: "acct-a", key: "sk-a"})
	for range 2 {
		if status, body := clientPost(t, base, "/v1/chat/completions", plainBody, nil); status == http.StatusOK {
			t.Fatalf("a model the account lacks: 200 %s", body)
		}
	}
	if n := len(usedKeys(u)); n != 1 {
		t.Errorf("the upstream got %d requests, want 1: the account rests for the model it lacks", n)
	}
	if h := accountHealth(t, base, "acct-a"); h.State != "ok" || !strings.Contains(h.Why, "gpt-test") || h.Until == nil || time.Until(*h.Until) < 11*time.Hour {
		t.Errorf("health = %+v, want ok, the missing model and when it is tried again", h)
	}
	list := runCLIAgreeing(t, nil, "account", "list", "--url", base, "--key", managementKey)
	if !strings.Contains(list.stdout, "The model `gpt-test` does not exist") {
		t.Errorf("account list does not name the missing model:\n%s", list.stdout)
	}

	has.Store(true)
	var reply struct{ Result struct{ OK bool } }
	if code := manage(t, base, "POST", "/accounts/acct-a/test", map[string]string{"model": "gpt-test"}, &reply); code != http.StatusOK || !reply.Result.OK {
		t.Fatalf("account test: %d %+v", code, reply)
	}
	if h := accountHealth(t, base, "acct-a"); h.Why != "" || h.Until != nil {
		t.Errorf("health after a passing test = %+v, want nothing held", h)
	}
	if status, body := clientPost(t, base, "/v1/chat/completions", plainBody, nil); status != http.StatusOK {
		t.Errorf("after a passing test: %d %s, want 200", status, body)
	}
}
