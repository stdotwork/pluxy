package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
)

func TestCodexGatewayKeyGoesOnlyToItsAddress(t *testing.T) {
	t.Parallel()
	gateway := codextest.New(t)
	key := gateway.IssueToken("text")
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), key) {
			elsewhere.Add(1)
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(other.Close)
	proxy := newHTTPProxy(t, false)
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"proxy_url":       proxy.URL("http"),
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	toGateway := func() int {
		n := 0
		for _, r := range gateway.Requests() {
			if r.Header.Get("Authorization") == "Bearer "+key {
				n++
			}
		}
		return n
	}
	chat := func(model string) int {
		t.Helper()
		code, _ := clientPost(t, base, "/v1/responses", `{"model":"`+model+`","input":"hi"}`, nil)
		return code
	}
	patch := func(settings any) {
		t.Helper()
		if code := manage(t, base, "PATCH", "/accounts/gw", map[string]any{"settings": settings}, nil); code != http.StatusOK {
			t.Fatalf("PATCH settings %v: status %d", settings, code)
		}
	}

	var l loginReply
	body := map[string]any{"id": "gw", "method": "api_key", "settings": map[string]any{"base_url": nil},
		"input": map[string]string{"api_key": key, "base_url": gateway.URL}}
	if code := manage(t, base, "POST", "/accounts", body, &l); code != http.StatusAccepted {
		t.Fatalf("adding the account: status %d", code)
	}
	for deadline := time.Now().Add(15 * time.Second); l.Login.State == "pending" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("adding the account with the gateway's address and base_url null: %+v", l.Login)
	}

	if code := chat("gpt-codextest"); code != http.StatusOK || toGateway() != 1 {
		t.Errorf("with base_url null: status %d, %d requests at the gateway; want 200 and 1", code, toGateway())
	}
	patch(nil)
	if code := chat("gpt-codextest"); code != http.StatusOK || toGateway() != 2 {
		t.Errorf("with no settings: status %d, %d requests at the gateway; want 200 and 2", code, toGateway())
	}
	for name, c := range map[string]struct {
		body map[string]any
		want string
	}{
		"base_url naming another address":                   {map[string]any{"settings": map[string]any{"base_url": other.URL}}, "go with it"},
		"base_url naming another address and a key with it": {map[string]any{"settings": map[string]any{"base_url": other.URL}, "api_key": "sk-other-address"}, "bound"},
	} {
		var reply json.RawMessage
		if code := manage(t, base, "PATCH", "/accounts/gw", c.body, &reply); code != http.StatusBadRequest || !strings.Contains(string(reply), c.want) {
			t.Errorf("PATCH with %s: status %d %s, want 400 saying %q", name, code, reply, c.want)
		}
	}
	if code := chat("gpt-codextest"); code != http.StatusOK || toGateway() != 3 {
		t.Errorf("after the refused moves: status %d, %d requests at the gateway; want 200 and 3", code, toGateway())
	}
	if n := elsewhere.Load(); n != 0 {
		t.Errorf("the gateway's key reached another address %d times", n)
	}
	seen, _ := proxy.seen()
	for _, s := range seen {
		if strings.Contains(s, "openai.com") || strings.Contains(s, "chatgpt.com") {
			t.Errorf("the gateway's key was sent towards OpenAI: %s", s)
		}
	}
}
