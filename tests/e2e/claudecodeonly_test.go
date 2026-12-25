package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
)

func TestSubscriptionRefusingOtherClientsCoolsNothing(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	srv.ClaudeCodeOnly = true
	base := startClaudeCore(t)
	subscriptionLogin(t, base, srv, "max")

	plain := func() (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, base+"/v1/messages",
			strings.NewReader(`{"model":"claude-opus-4-6","max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Api-Key", clientKey)
		req.Header.Set("Anthropic-Version", "2023-06-01")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	for i := range 3 {
		sent := len(srv.Requests())
		code, body := plain()
		var reply struct {
			Error struct{ Type, Message string }
		}
		_ = json.Unmarshal([]byte(body), &reply)
		if code != http.StatusBadRequest || reply.Error.Type != "invalid_request_error" ||
			!strings.Contains(reply.Error.Message, "use an Anthropic API key account for other tools") {
			t.Errorf("plain request %d: status %d: %s; want 400 invalid_request_error that says what to use instead", i, code, body)
		}
		if n := len(srv.Requests()); n != sent+1 {
			t.Errorf("plain request %d did not reach the upstream once: %d requests before, %d after", i, sent, n)
		}
	}

	var list struct {
		Accounts []struct {
			ID        string
			Cooldowns []json.RawMessage
		}
	}
	if code := manage(t, base, "GET", "/accounts", nil, &list); code != http.StatusOK || len(list.Accounts) != 1 {
		t.Fatalf("GET /accounts: %d %+v", code, list)
	}
	if c := list.Accounts[0].Cooldowns; len(c) != 0 {
		t.Errorf("the refusals cooled the account: %s", c)
	}
	test := runCLI(t, nil, "account", "test", "max", "--model", "claude-opus-4-6", "--url", base, "--key", managementKey)
	if test.code == 0 || !strings.Contains(test.stderr, "use an Anthropic API key account for other tools") {
		t.Errorf("account test with a model: %+v, want a failure that says what to use instead", test)
	}
	if code, body := postClaudeCode(t, base); code != http.StatusOK {
		t.Errorf("Claude Code after the refusals: status %d: %s", code, body)
	}
}
