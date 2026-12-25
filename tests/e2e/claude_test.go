package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
)

func startClaudeCore(t *testing.T) string {
	t.Helper()
	return runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
}

func subscriptionLogin(t *testing.T, base string, srv *claudetest.Server, id string) {
	t.Helper()
	var l struct {
		Login struct {
			ID     string `json:"id"`
			State  string `json:"state"`
			Prompt *struct {
				Kind string `json:"kind"`
				URL  string `json:"url"`
			} `json:"prompt"`
			Error *struct{ Code, Message string } `json:"error"`
		} `json:"login"`
	}
	if code := manage(t, base, "POST", "/accounts", map[string]any{
		"id": id, "method": "subscription", "settings": srv.Settings(""),
	}, &l); code != http.StatusAccepted || l.Login.Prompt == nil || l.Login.Prompt.Kind != "browser" || l.Login.Prompt.URL == "" {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	redirect := claudetest.SignIn(t, l.Login.Prompt.URL)
	if code := manage(t, base, "POST", "/logins/"+l.Login.ID+"/input", map[string]any{
		"input": map[string]string{"redirect_url": redirect},
	}, nil); code/100 != 2 {
		t.Fatalf("sending the redirect address: status %d", code)
	}
	deadline := time.Now().Add(15 * time.Second)
	for l.Login.State == "pending" {
		if time.Now().After(deadline) {
			t.Fatal("the login did not finish")
		}
		time.Sleep(50 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}
}

const claudeCodeBody = `{"model":"claude-opus-4-6","max_tokens":1024,` +
	`"system":[{"type":"text","text":"You are Claude Code, Anthropic's official CLI for Claude.","cache_control":{"type":"ephemeral"}}],` +
	`"messages":[{"role":"user","content":"List the files."},` +
	`{"role":"assistant","content":[{"type":"thinking","thinking":"I should call ls.","signature":"EqoBCkgIARABGAIiQL7example"},` +
	`{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]},` +
	`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"a.txt"}]}]}`

var claudeCodeHourBody = strings.Replace(claudeCodeBody, `"cache_control":{"type":"ephemeral"}`, `"cache_control":{"type":"ephemeral","ttl":"1h"}`, 1)

func postClaudeCode(t *testing.T, base string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, base+"/v1/messages", strings.NewReader(claudeCodeBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", clientKey)
	req.Header.Set("Anthropic-Version", "2023-06-01")
	req.Header.Set("Anthropic-Beta", "claude-code-20250219,interleaved-thinking-2025-05-14")
	req.Header.Set("User-Agent", "claude-cli/2.1.0 (external, cli)")
	req.Header.Set("X-App", "cli")
	req.Header.Set("X-Stainless-Lang", "js")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestClaudeSubscription(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	base := startClaudeCore(t)
	subscriptionLogin(t, base, srv, "max")

	if code, body := postClaudeCode(t, base); code != http.StatusOK {
		t.Fatalf("Claude Code request: status %d: %s", code, body)
	}
	got := srv.Requests()[0]
	var forwarded any
	if json.Unmarshal(got.Body, &forwarded) != nil || !sameJSON(forwarded, claudeCodeHourBody) {
		t.Errorf("upstream body:\n got %s\nwant %s", got.Body, claudeCodeHourBody)
	}
	for h, want := range map[string]string{
		"Anthropic-Version": "2023-06-01",
		"Anthropic-Beta":    "claude-code-20250219,interleaved-thinking-2025-05-14,oauth-2025-04-20,extended-cache-ttl-2025-04-11",
		"User-Agent":        "claude-cli/2.1.0 (external, cli)",
		"X-App":             "cli",
		"X-Stainless-Lang":  "js",
		"X-Api-Key":         "",
	} {
		if v := got.Header.Get(h); v != want {
			t.Errorf("upstream %s = %q, want %q", h, v, want)
		}
	}
	access, ok := strings.CutPrefix(got.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(access, "claudetest-access-") {
		t.Fatalf("upstream Authorization = %q, want the subscription's access token", got.Header.Get("Authorization"))
	}

	resp := post(t, context.Background(), base, clientKey,
		`{"model":"claude-opus-4-6","reasoning_effort":"high","messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"Hi"}]}`)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "Hello") {
		t.Fatalf("Chat request: status %d: %s", resp.StatusCode, b)
	}
	chat := srv.Requests()[1]
	var sent struct {
		System       []struct{ Text string } `json:"system"`
		Thinking     map[string]any          `json:"thinking"`
		OutputConfig map[string]any          `json:"output_config"`
	}
	if err := json.Unmarshal(chat.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.System) != 1 || sent.System[0].Text != "Be brief." {
		t.Errorf("translated system = %+v, want only the client's own", sent.System)
	}
	if sent.Thinking["type"] != "adaptive" || sent.OutputConfig["effort"] != "high" {
		t.Errorf("translated thinking = %v, output_config = %v; want adaptive, effort high", sent.Thinking, sent.OutputConfig)
	}
	if ua, app := chat.Header.Get("User-Agent"), chat.Header.Get("X-App"); strings.HasPrefix(ua, "claude-cli") || app != "" {
		t.Errorf("a Chat client went upstream as User-Agent %q, X-App %q", ua, app)
	}
	if v := chat.Header.Get("Anthropic-Beta"); v != "oauth-2025-04-20" {
		t.Errorf("translated request Anthropic-Beta = %q, want only the OAuth beta", v)
	}

	srv.Revoke(access)
	const n = 20
	var wg sync.WaitGroup
	codes := make([]int, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = postClaudeCode(t, base)
		}()
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Errorf("request %d after the token stopped working: status %d", i, c)
		}
	}
	if r := srv.Renewals(); r != 1 {
		t.Errorf("renewals = %d, want 1", r)
	}
}

func TestClaudeSetupToken(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	base := startClaudeCore(t)
	token := srv.SetupToken()
	var l struct {
		Login struct {
			ID    string                          `json:"id"`
			State string                          `json:"state"`
			Error *struct{ Code, Message string } `json:"error"`
		} `json:"login"`
	}
	if code := manage(t, base, "POST", "/accounts", map[string]any{
		"id": "setup", "method": "setup_token", "settings": srv.Settings(""), "input": map[string]string{"setup_token": token},
	}, &l); code != http.StatusAccepted {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	deadline := time.Now().Add(15 * time.Second)
	for l.Login.State == "pending" {
		if time.Now().After(deadline) {
			t.Fatal("the login did not finish")
		}
		time.Sleep(50 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}

	if code, body := postClaudeCode(t, base); code != http.StatusOK {
		t.Fatalf("Claude Code request: status %d: %s", code, body)
	}
	got := srv.Requests()[0]
	var forwarded any
	if json.Unmarshal(got.Body, &forwarded) != nil || !sameJSON(forwarded, claudeCodeHourBody) {
		t.Errorf("upstream body:\n got %s\nwant %s", got.Body, claudeCodeHourBody)
	}
	for h, want := range map[string]string{
		"Authorization":  "Bearer " + token,
		"X-Api-Key":      "",
		"Anthropic-Beta": "claude-code-20250219,interleaved-thinking-2025-05-14,oauth-2025-04-20,extended-cache-ttl-2025-04-11",
		"User-Agent":     "claude-cli/2.1.0 (external, cli)",
		"X-App":          "cli",
	} {
		if v := got.Header.Get(h); v != want {
			t.Errorf("upstream %s = %q, want %q", h, v, want)
		}
	}
}

func TestClaudeSetupTokenIsCheckedAndAddedOnce(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	srv.InferenceOnly = true
	base := startClaudeCore(t)
	signIn := func(id, token string) (state, code, sameAs string) {
		t.Helper()
		var l struct {
			Login struct {
				ID     string                          `json:"id"`
				State  string                          `json:"state"`
				SameAs string                          `json:"same_as"`
				Error  *struct{ Code, Message string } `json:"error"`
			} `json:"login"`
		}
		if code := manage(t, base, "POST", "/accounts", map[string]any{
			"id": id, "method": "setup_token", "settings": srv.Settings(""), "input": map[string]string{"setup_token": token},
		}, &l); code != http.StatusAccepted {
			t.Fatalf("starting the sign-in: status %d, %+v", code, l.Login)
		}
		deadline := time.Now().Add(15 * time.Second)
		for l.Login.State == "pending" {
			if time.Now().After(deadline) {
				t.Fatal("the sign-in did not finish")
			}
			time.Sleep(50 * time.Millisecond)
			manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
		}
		if l.Login.Error != nil {
			code = l.Login.Error.Code
		}
		return l.Login.State, code, l.Login.SameAs
	}
	if state, code, _ := signIn("made-up", "sk-ant-oat01-made-up"); state != "failed" || code != "auth" {
		t.Errorf("a made-up setup token ended %s (%s), want failed with auth", state, code)
	}
	token := srv.SetupToken()
	if state, code, _ := signIn("setup", token); state != "done" {
		t.Fatalf("a working setup token ended %s (%s)", state, code)
	}
	before := len(srv.Requests())
	check := runCLI(t, nil, "account", "test", "setup", "--url", base, "--key", managementKey)
	if check.code == 0 || !strings.Contains(check.stderr, "quota check failed") || len(srv.Requests()) != before {
		t.Fatalf("inference-only token: %+v, want a failed quota check without a message", check)
	}
	if state, code, sameAs := signIn("setup-again", token); state != "failed" || code != "same_account" || sameAs != "setup" {
		t.Errorf("the same setup token again ended %s (%s, same as %q), want same_account naming setup", state, code, sameAs)
	}
	var list accountList
	manage(t, base, "GET", "/accounts", nil, &list)
	if len(list.Accounts) != 1 || list.Accounts[0].ID != "setup" {
		t.Errorf("accounts = %+v, want only setup", list.Accounts)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("checking setup tokens sent %d message requests, want none", n)
	}
}

func TestClaudeSetupTokenStoredAsAKeyIsASubscription(t *testing.T) {
	t.Parallel()
	for _, where := range []string{"credentials", "config"} {
		t.Run(where, func(t *testing.T) {
			srv := claudetest.New(t)
			token := srv.SetupToken()
			creds := filepath.Join(t.TempDir(), "credentials")
			if err := os.MkdirAll(creds, 0o700); err != nil {
				t.Fatal(err)
			}
			var accounts []any
			var record []byte
			if where == "credentials" {
				record, _ = json.Marshal(map[string]any{
					"format": 0, "id": "stored", "extension": "pluxy/claude", "registration": "reg-1", "version": 1, "state": "active",
					"account":    map[string]any{"settings": json.RawMessage(srv.Settings(""))},
					"credential": map[string]any{"kind": "api_key", "api_key": token},
				})
				if err := os.WriteFile(filepath.Join(creds, "stored.json"), record, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				accounts = append(accounts, map[string]any{
					"id": "stored", "settings": srv.Settings(""), "models": []string{"claude-opus-4-6"},
					"credential": map[string]any{"kind": "api_key", "api_key": token},
				})
			}
			base := runCore(t, map[string]any{
				"listen":          "127.0.0.1:0",
				"client_keys":     []string{clientKey},
				"management_key":  managementKeyHash,
				"credentials_dir": creds,
				"extension":       map[string]any{"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"), "accounts": accounts},
			})
			var list struct {
				Accounts []struct{ ID, Kind string } `json:"accounts"`
			}
			if code := manage(t, base, "GET", "/accounts", nil, &list); code != http.StatusOK || len(list.Accounts) != 1 {
				t.Fatalf("listing accounts: status %d, %+v", code, list.Accounts)
			}
			if a := list.Accounts[0]; a.ID != "stored" || a.Kind != "oauth" {
				t.Errorf("account = %+v, want the setup token listed as oauth", a)
			}
			check := runCLI(t, nil, "account", "test", "stored", "--url", base, "--key", managementKey)
			if check.code != 0 || !strings.Contains(check.stdout, "quota checked") || len(srv.Requests()) != 0 {
				t.Fatalf("stored setup token: %+v, want a quota check without a message", check)
			}
			if code, body := postClaudeCode(t, base); code != http.StatusOK {
				t.Fatalf("Claude Code request: status %d: %s", code, body)
			}
			var events struct {
				Events []struct {
					AccountKind string `json:"account_kind"`
				} `json:"events"`
			}
			if code := manage(t, base, "GET", "/usage/events", nil, &events); code != http.StatusOK || len(events.Events) != 1 || events.Events[0].AccountKind != "oauth" {
				t.Errorf("usage events = status %d, %+v; want the one request routed as oauth", code, events.Events)
			}
			got := srv.Requests()[0]
			if got.Header.Get("Authorization") != "Bearer "+token || got.Header.Get("X-Api-Key") != "" {
				t.Errorf("upstream Authorization = %q, X-Api-Key = %q; want the setup token as a bearer token only", got.Header.Get("Authorization"), got.Header.Get("X-Api-Key"))
			}
			if record != nil {
				if after, err := os.ReadFile(filepath.Join(creds, "stored.json")); err != nil || !bytes.Equal(after, record) {
					t.Errorf("the stored record changed (read error %v)", err)
				}
			}
		})
	}
}

func TestClaudeAPIKey(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	key := srv.IssueKey()
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "key", "settings": srv.Settings(""),
				"credential": map[string]any{"kind": "api_key", "api_key": key},
				"models":     []string{"claude-opus-4-6"},
			}},
		},
	})
	if code, body := postClaudeCode(t, base); code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	got := srv.Requests()[0]
	if got.Header.Get("X-Api-Key") != key || got.Header.Get("Authorization") != "Bearer "+key {
		t.Errorf("upstream X-Api-Key = %q, Authorization = %q; want the key in both x-api-key and a bearer token", got.Header.Get("X-Api-Key"), got.Header.Get("Authorization"))
	}
	if v := got.Header.Get("Anthropic-Beta"); v != "claude-code-20250219,interleaved-thinking-2025-05-14" {
		t.Errorf("upstream Anthropic-Beta = %q, want the client's", v)
	}
	check := runCLI(t, nil, "account", "test", "key", "--url", base, "--key", managementKey)
	if check.code != 0 || !strings.Contains(check.stdout, "answered") || len(srv.Requests()) != 2 {
		t.Fatalf("API key test: %+v, want a model reply", check)
	}
}

func TestClaudeGatewayKeySignedInAgainStaysAtTheGateway(t *testing.T) {
	t.Parallel()
	gateway := claudetest.New(t)
	key := gateway.IssueKey()
	proxy := newHTTPProxy(t, false)
	creds := filepath.Join(t.TempDir(), "credentials")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	record, _ := json.Marshal(map[string]any{
		"format": 0, "id": "claude", "extension": "pluxy/claude", "registration": "reg-1", "version": 1, "state": "reauth_required",
		"credential": map[string]any{"kind": "api_key", "api_key": "sk-ant-api-signed-out"},
	})
	if err := os.WriteFile(filepath.Join(creds, "claude.json"), record, 0o600); err != nil {
		t.Fatal(err)
	}
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"proxy_url":       proxy.URL("http"),
		"credentials_dir": creds,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	signIn := func(path string, body map[string]any) loginReply {
		t.Helper()
		var l loginReply
		if code := manage(t, base, "POST", path, body, &l); code != http.StatusAccepted {
			t.Fatalf("%s: status %d", path, code)
		}
		deadline := time.Now().Add(15 * time.Second)
		for l.Login.State == "pending" && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
			manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
		}
		return l
	}
	settings := func() map[string]any {
		t.Helper()
		var list struct {
			Accounts []struct {
				ID       string         `json:"id"`
				Settings map[string]any `json:"settings"`
			} `json:"accounts"`
		}
		manage(t, base, "GET", "/accounts", nil, &list)
		for _, a := range list.Accounts {
			if a.ID == "claude" {
				return a.Settings
			}
		}
		t.Fatalf("no account claude in %+v", list.Accounts)
		return nil
	}

	if s := settings(); s["base_url"] != nil {
		t.Fatalf("the account starts with base_url %v, want none", s["base_url"])
	}
	if l := signIn("/accounts/claude/login", map[string]any{"method": "api_key", "input": map[string]string{"api_key": key, "base_url": gateway.URL}}); l.Login.State != "done" {
		t.Fatalf("signing in again with the gateway's address: %+v", l.Login)
	}
	if s := settings(); s["base_url"] != gateway.URL {
		t.Errorf("after a sign-in with the gateway's address the account's base_url is %v, want %s", s["base_url"], gateway.URL)
	}
	l := signIn("/accounts/claude/login", map[string]any{"method": "api_key", "input": map[string]string{"api_key": key}})
	if l.Login.State != "done" {
		t.Errorf("signing in again with the address empty ended %s (%+v), want done with the key checked at the gateway", l.Login.State, l.Login.Error)
	}
	seen, _ := proxy.seen()
	for _, s := range seen {
		if strings.Contains(s, "anthropic.com") {
			t.Errorf("the gateway's key was sent towards Anthropic: %s", s)
		}
	}
}

func TestSignInPageSaysWhenTheAccountIsAlreadyAdded(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	base := startClaudeCore(t)
	subscriptionLogin(t, base, srv, "max")

	var settings map[string]any
	if err := json.Unmarshal(srv.Settings(""), &settings); err != nil {
		t.Fatal(err)
	}
	delete(settings, "callback_listen")
	var l struct {
		Login struct {
			ID     string `json:"id"`
			State  string `json:"state"`
			SameAs string `json:"same_as"`
			Prompt *struct {
				URL string `json:"url"`
			} `json:"prompt"`
			Error *struct{ Code, Message string } `json:"error"`
		} `json:"login"`
	}
	if code := manage(t, base, "POST", "/accounts", map[string]any{"id": "again", "method": "subscription", "settings": settings}, &l); code != http.StatusAccepted || l.Login.Prompt == nil {
		t.Fatalf("starting the second sign-in: status %d, %+v", code, l.Login)
	}
	redirect := claudetest.SignIn(t, l.Login.Prompt.URL)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(redirect)
	if err != nil {
		t.Fatalf("the browser could not reach pluxy's callback: %v", err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	if l.Login.State != "failed" || l.Login.Error == nil || l.Login.Error.Code != "same_account" || l.Login.SameAs != "max" {
		t.Fatalf("the second sign-in: %+v, want it failed as the same account as max; page %q", l.Login, page)
	}
	for _, want := range []string{"Not added:", "which pluxy already has", "--update-existing", "Update its sign-in"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the page the browser got is %q, want it to say %q", page, want)
		}
	}
	if strings.Contains(string(page), "Signed in.") {
		t.Errorf("the page the browser got says signed in: %q", page)
	}
}

func TestClaudeSubscriptionAccountCheck(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	base := startClaudeCore(t)
	subscriptionLogin(t, base, srv, "max")
	waitChecks(t, base, func(states map[string]string) bool { return states["max"] != "" && states["max"] != "checking" })
	for range 2 {
		before := len(srv.OAuthRequests())
		r := runCLI(t, nil, "account", "test", "max", "--url", base, "--key", managementKey)
		if r.code != 0 || !strings.Contains(r.stdout, "quota") || !strings.Contains(r.stdout, "63%") {
			t.Fatalf("account test: %+v", r)
		}
		calls := srv.OAuthRequests()[before:]
		if len(calls) == 0 || calls[0].Prefix != "/api/oauth/usage" || len(srv.Requests()) != 0 {
			t.Fatalf("got %d OAuth calls and %d messages, want fresh usage and no messages", len(calls), len(srv.Requests()))
		}
	}
	r := runCLI(t, nil, "account", "test", "max", "--model", "claude-opus-4-6", "--url", base, "--key", managementKey)
	if r.code != 0 || !strings.Contains(r.stdout, "answered") || len(srv.Requests()) != 1 {
		t.Fatalf("explicit model test: %+v, want one message", r)
	}
	if code := manage(t, base, "PATCH", "/accounts/max", map[string]any{"disabled": true}, nil); code != http.StatusOK {
		t.Fatalf("disable: status %d", code)
	}
	before := len(srv.OAuthRequests())
	if code := manage(t, base, "POST", "/accounts/max/test", nil, nil); code != http.StatusConflict || len(srv.OAuthRequests()) != before {
		t.Fatalf("disabled check: status %d, want conflict without a quota read", code)
	}
}

func TestClaudeSubscriptionCheckPreservesRateLimit(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		w.Header().Set("Retry-After", "600")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"rate limited"}}`)
	}
	base := startClaudeCore(t)
	subscriptionLogin(t, base, srv, "max")
	if code, body := postClaudeCode(t, base); code != http.StatusTooManyRequests {
		t.Fatalf("prime rate limit: %d %s", code, body)
	}
	cooldown := func() json.RawMessage {
		t.Helper()
		var list struct {
			Accounts []struct{ Cooldowns []json.RawMessage }
		}
		if code := manage(t, base, "GET", "/accounts", nil, &list); code != http.StatusOK || len(list.Accounts) != 1 || len(list.Accounts[0].Cooldowns) != 1 {
			t.Fatalf("want one active cooldown, got %d %+v", code, list)
		}
		return list.Accounts[0].Cooldowns[0]
	}
	before, messages := cooldown(), len(srv.Requests())
	check := runCLI(t, nil, "account", "test", "max", "--url", base, "--key", managementKey)
	if after := cooldown(); check.code != 0 || !bytes.Equal(before, after) || len(srv.Requests()) != messages {
		t.Fatalf("quota check %+v: cooldown %s became %s, messages %d became %d", check, before, after, messages, len(srv.Requests()))
	}
}
