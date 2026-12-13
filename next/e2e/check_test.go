package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

type checkUpstream struct {
	*httptest.Server
	release chan struct{}
	mu      sync.Mutex
	lists   map[string]int
	posts   int
}

func newCheckUpstream(t *testing.T) *checkUpstream {
	u := &checkUpstream{release: make(chan struct{}), lists: map[string]int{}}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			u.mu.Lock()
			u.lists[key]++
			u.mu.Unlock()
			switch key {
			case "sk-good":
				io.WriteString(w, `{"object":"list","data":[{"id":"gpt-test","object":"model"},{"id":"gpt-other","object":"model"}]}`)
			case "sk-slow":
				select {
				case <-u.release:
				case <-r.Context().Done():
					return
				}
				io.WriteString(w, `{"object":"list","data":[]}`)
			default:
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			u.mu.Lock()
			u.posts++
			u.mu.Unlock()
			io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"gpt-test",`+
				`"choices":[{"index":0,"message":{"role":"assistant","content":"Hello"},"finish_reason":"stop"}],`+
				`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.Close)
	t.Cleanup(func() {
		select {
		case <-u.release:
		default:
			close(u.release)
		}
	})
	return u
}

func (u *checkUpstream) counts() (map[string]int, int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	lists := map[string]int{}
	for k, v := range u.lists {
		lists[k] = v
	}
	return lists, u.posts
}

type accountChecks struct {
	Accounts []struct {
		ID    string `json:"id"`
		Check *struct {
			State  string `json:"state"`
			Detail string `json:"detail"`
			Error  *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"check"`
	} `json:"accounts"`
}

func waitChecks(t *testing.T, base string, ok func(map[string]string) bool) accountChecks {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var list accountChecks
		if code := manage(t, base, "GET", "/accounts", nil, &list); code != http.StatusOK {
			t.Fatalf("GET /accounts: %d", code)
		}
		states := map[string]string{}
		for _, a := range list.Accounts {
			if a.Check != nil {
				states[a.ID] = a.Check.State
			}
		}
		if ok(states) {
			return list
		}
		if time.Now().After(deadline) {
			t.Fatalf("account checks did not settle: %v", states)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStartupAccountCheck(t *testing.T) {
	u := newCheckUpstream(t)
	account := func(id, key string) map[string]any {
		return map[string]any{
			"id":         id,
			"models":     []string{"gpt-test"},
			"settings":   map[string]any{"base_url": u.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": key},
		}
	}
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{account("good", "sk-good"), account("bad", "sk-revoked"), account("slow", "sk-slow")},
		},
	}
	base, path, logs := runCoreArgs(t, cfg)

	list := waitChecks(t, base, func(s map[string]string) bool { return s["good"] == "ok" && s["bad"] == "failed" })
	for _, a := range list.Accounts {
		switch a.ID {
		case "good":
			if a.Check.Detail != "the upstream lists 2 models" {
				t.Errorf("good account's check detail = %q", a.Check.Detail)
			}
		case "bad":
			if a.Check.Error == nil || a.Check.Error.Code != "auth" || !strings.Contains(a.Check.Error.Message, "Incorrect API key") {
				t.Errorf("bad account's check error = %+v; want code auth with the upstream's message", a.Check.Error)
			}
		case "slow":
			if a.Check == nil || a.Check.State != "checking" {
				t.Errorf("slow account's check = %+v; want checking while the upstream holds it", a.Check)
			}
		}
	}
	logs.waitFor(t, `account "good": check passed: the upstream lists 2 models`)
	all := logs.waitFor(t, `account "bad": check failed: auth`)
	if strings.Contains(all, "sk-revoked") || strings.Contains(all, "sk-good") {
		t.Errorf("core logged an upstream key; log:\n%s", all)
	}
	if _, posts := u.counts(); posts != 0 {
		t.Errorf("checks made %d generations upstream, want none", posts)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Hello") {
		t.Fatalf("request while a check hangs: %d %s", resp.StatusCode, body)
	}
	close(u.release)
	waitChecks(t, base, func(s map[string]string) bool { return s["slow"] == "ok" })

	cfg["extension"].(map[string]any)["accounts"] = []any{account("good", "sk-good"), account("bad", "sk-good"), account("slow", "sk-slow")}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := manage(t, base, "POST", "/reload", nil, nil); code != http.StatusOK {
		t.Fatalf("POST /reload: %d", code)
	}
	waitChecks(t, base, func(s map[string]string) bool { return s["bad"] == "ok" })
	lists, _ := u.counts()
	if lists["sk-good"] != 2 || lists["sk-slow"] != 1 || lists["sk-revoked"] != 1 {
		t.Errorf("model list calls by key = %v; want sk-good 2 (good at start, bad after the reload), sk-slow 1, sk-revoked 1", lists)
	}
}

func TestSettingsSecretIsRedacted(t *testing.T) {
	// Nothing listens on port 1, and a test run, not being root, cannot bind it. A port taken
	// from 127.0.0.1:0 and closed again could be the one core binds next.
	const closed = "127.0.0.1:1"
	const secret = "sk-settings-token-e2e"
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "tokened",
				"models":     []string{"gpt-test"},
				"settings":   map[string]any{"base_url": "http://" + closed + "/v1?token=" + secret},
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-good"},
			}},
		},
	}
	base, path, logs := runCoreArgs(t, cfg)

	list := waitChecks(t, base, func(s map[string]string) bool { return s["tokened"] == "failed" })
	if e := list.Accounts[0].Check.Error; e == nil || !strings.Contains(e.Message, "upstream unreachable") ||
		strings.Contains(e.Message, secret) || !strings.Contains(e.Message, "[redacted]") {
		t.Errorf("check error = %+v; want the unreachable upstream with the URL redacted", e)
	}
	var raw json.RawMessage
	manage(t, base, "GET", "/accounts", nil, &raw)
	if strings.Contains(string(raw), secret) {
		t.Errorf("GET /accounts holds the settings secret: %s", raw)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK || !strings.Contains(string(body), "upstream unreachable") ||
		strings.Contains(string(body), secret) || !strings.Contains(string(body), "[redacted]") {
		t.Errorf("reply %d %s; want the unreachable upstream with the URL redacted", resp.StatusCode, body)
	}

	if all := logs.waitFor(t, `account "tokened": check failed: unavailable: upstream unreachable`); strings.Contains(all, secret) {
		t.Errorf("core logged the settings secret; log:\n%s", all)
	}
	manage(t, base, "GET", "/request-error-logs", nil, nil)
	files := 0
	_ = filepath.WalkDir(filepath.Join(filepath.Dir(path), "logs"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files++
			if b, _ := os.ReadFile(p); strings.Contains(string(b), secret) {
				t.Errorf("%s holds the settings secret:\n%s", filepath.Base(p), b)
			}
		}
		return nil
	})
	if files == 0 {
		t.Error("core wrote no error log for the failed request")
	}
}

func TestLoginAccountCheck(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	base, _ := startOAuthCore(t)
	deviceLogin(t, base, srv, "work")
	list := waitChecks(t, base, func(s map[string]string) bool { return s["work"] == "ok" })
	if d := list.Accounts[0].Check.Detail; d != "the provider accepted the token" {
		t.Errorf("check detail = %q", d)
	}
	checked := srv.CheckTokens()
	if len(checked) != 1 || checked[0] == "" {
		t.Fatalf("check calls = %d (%q), want one with the login's token", len(checked), checked)
	}
	if n := len(srv.ChatTokens()); n != 0 {
		t.Errorf("the check made %d generations, want none", n)
	}

	var out map[string]any
	if code := manage(t, base, "POST", "/accounts/work/refresh", nil, &out); code != http.StatusOK {
		t.Fatalf("POST /accounts/work/refresh: %d %v", code, out)
	}
	if code := manage(t, base, "POST", "/reload", nil, nil); code != http.StatusOK {
		t.Fatalf("POST /reload: %d", code)
	}
	postOK(t, base, plainBody)
	waitChecks(t, base, func(s map[string]string) bool { return s["work"] == "ok" })
	if n := len(srv.CheckTokens()); n != 1 {
		t.Errorf("check calls after a renewal and a reload = %d, want still 1", n)
	}

	if l := reauthDevice(t, base, srv, "work"); l.Login.State != "done" {
		t.Fatalf("signing in to work again ended %+v", l.Login)
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(srv.CheckTokens()) < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if checked := srv.CheckTokens(); len(checked) != 2 || checked[1] == checked[0] {
		t.Errorf("check calls after a new sign-in = %d (%q), want a second one with the new sign-in's token", len(checked), checked)
	}
}
