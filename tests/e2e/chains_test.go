package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestChainServesFromTheNextStep(t *testing.T) {
	t.Parallel()
	var claudeCalls atomic.Int32
	claude := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/messages" && r.Method == http.MethodPost {
			claudeCalls.Add(1)
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your rate limit."}}`)
			return
		}
		io.WriteString(w, `{"data":[{"type":"model","id":"claude-opus-5-5"}],"has_more":false}`)
	}))
	t.Cleanup(claude.Close)
	codex := codextest.New(t)
	claudeAccount := func(id, key string) map[string]any {
		return map[string]any{"id": id, "models": []string{"claude-opus-5-5"}, "settings": map[string]any{"base_url": claude.URL},
			"credential": map[string]any{"kind": "api_key", "api_key": key}}
	}
	base, _, logs := runCoreArgs(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{claudeAccount("claude-a", "sk-ant-api-a"), claudeAccount("claude-b", "sk-ant-api-b")},
		},
		"extensions": map[string]any{"pluxy/codex": map[string]any{"accounts": []any{map[string]any{
			"id": "codex-a", "models": []string{"gpt-6.1-sol", "claude-opus-5-5"},
			"settings":   map[string]any{"base_url": codex.URL},
			"credential": map[string]any{"kind": "api_key", "api_key": codex.IssueToken("text")},
		}}}},
	}, "-bundled", bundledRegistry(t, map[string]string{"pluxy/codex": filepath.Join("codex", "pluxy-codex")}))
	logs.waitFor(t, "config revision 1 active")
	installBundled(t, base, "pluxy/codex")
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}

	const body = `{"model":"claude-opus-5-5","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`
	ask := func() (*http.Response, explainBody) {
		t.Helper()
		resp := postPath(t, context.Background(), base, "/v1/messages", clientKey, body)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var b explainBody
		_ = json.Unmarshal(raw, &b)
		return resp, b
	}
	claudeError := func(when string) {
		t.Helper()
		resp, b := ask()
		if resp.StatusCode != http.StatusTooManyRequests || b.Error.Pluxy == nil {
			t.Fatalf("%s: status %d, pluxy %+v; want Claude's 429", when, resp.StatusCode, b.Error.Pluxy)
		}
		if p := resp.Header.Get("X-Pluxy-Provider"); p != "" && p != "pluxy/claude" {
			t.Errorf("%s: X-Pluxy-Provider = %q", when, p)
		}
		for _, x := range b.Error.Pluxy.Tried {
			if x.Provider != "pluxy/claude" {
				t.Errorf("%s: tried %+v, an account of another provider", when, x)
			}
		}
		if n := len(codex.Requests()); n != 0 {
			t.Errorf("%s: Codex got %d requests; codex-a also lists claude-opus-5-5, but Claude's accounts come first in the config and two providers do not pool", when, n)
		}
	}

	claudeError("no chain")
	if n := claudeCalls.Load(); n != 2 {
		t.Errorf("Claude got %d requests, want one per account", n)
	}

	r := runCLI(t, env, "chain", "set", "claude-opus-5-5", "claude-opus-5-5@pluxy/claude", "gpt-6.1-sol")
	if r.code != 0 {
		t.Fatalf("chain set: %s", r)
	}
	r = runCLI(t, env, "chain", "list")
	if r.code != 0 || !strings.Contains(r.stdout, "claude-opus-5-5@pluxy/claude") || !strings.Contains(r.stdout, "gpt-6.1-sol") {
		t.Errorf("chain list: %s", r)
	}

	resp, b := ask()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with the chain: status %d, %+v", resp.StatusCode, b)
	}
	for h, want := range map[string]string{"X-Pluxy-Provider": "pluxy/codex", "X-Pluxy-Model": "gpt-6.1-sol"} {
		if got := resp.Header.Get(h); got != want {
			t.Errorf("with the chain: %s = %q, want %q", h, got, want)
		}
	}
	if n := claudeCalls.Load(); n != 2 {
		t.Errorf("Claude got %d requests, want still 2: its blocked accounts are not tried again", n)
	}
	code, raw := mcall(t, base, managementKey, http.MethodGet, "/usage/events", nil)
	var events struct {
		Events []struct {
			Model, Provider string
			ChainStep       int `json:"chain_step"`
		} `json:"events"`
	}
	if code != http.StatusOK || json.Unmarshal(raw, &events) != nil || len(events.Events) == 0 {
		t.Fatalf("GET /usage/events: %d %s", code, raw)
	}
	if e := events.Events[len(events.Events)-1]; e.ChainStep != 2 || e.Provider != "pluxy/codex" || e.Model != "claude-opus-5-5" {
		t.Errorf("last usage event %+v, want chain_step 2 on pluxy/codex for claude-opus-5-5", e)
	}
	r = runCLI(t, env, "route", "claude-opus-5-5")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy/codex") || !strings.Contains(r.stdout, "cooling") {
		t.Errorf("route: %s", r)
	}

	nine := []string{"chain", "set", "too-long"}
	for range 9 {
		nine = append(nine, "gpt-6.1-sol")
	}
	for _, args := range [][]string{nine, {"chain", "set", "x", "no-such-model"}, {"chain", "set", "x", "gpt-6.1-sol@pluxy/claude"},
		{"chain", "set", "x", "claude-opus-5-5"}} {
		if r := runCLI(t, env, args...); r.code != 6 {
			t.Errorf("%q: %s; want exit 6 (core refused it)", args, r)
		}
	}
	if code := manage(t, base, http.MethodPut, "/chains/x", map[string]any{
		"steps": []map[string]any{{"model": "gpt-6.1-sol", "provider": "bad"}},
	}, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("PUT a step with provider %q: %d, want 422", "bad", code)
	}

	if r := runCLI(t, env, "chain", "set", "CLAUDE-OPUS-5-5", "claude-opus-5-5@pluxy/claude", "gpt-6.1-sol"); r.code != 0 {
		t.Fatalf("chain set under the name in capitals: %s", r)
	}
	var chains struct {
		Chains []struct {
			Name string `json:"name"`
		} `json:"chains"`
	}
	if code := manage(t, base, http.MethodGet, "/chains", nil, &chains); code != http.StatusOK || len(chains.Chains) != 1 || chains.Chains[0].Name != "CLAUDE-OPUS-5-5" {
		t.Errorf("after setting the chain under its name in capitals: %d %+v, want that one chain", code, chains.Chains)
	}
	if r := runCLI(t, env, "chain", "remove", "claude-opus-5-5"); r.code != 0 {
		t.Fatalf("chain remove: %s", r)
	}
	if r := runCLI(t, env, "chain", "remove", "claude-opus-5-5"); r.code != 5 {
		t.Errorf("removing a chain that is not there: %s; want exit 5", r)
	}
	codexBefore := len(codex.Requests())
	resp, _ = ask()
	if resp.StatusCode != http.StatusTooManyRequests || len(codex.Requests()) != codexBefore {
		t.Errorf("after chain remove: status %d, Codex requests %d then %d; want Claude's 429 and none", resp.StatusCode, codexBefore, len(codex.Requests()))
	}
}

func TestNeedsLoginKeepsTheProvider(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "credentials")
	store, err := cred.Open(cred.FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(cred.Record{ID: "claude-login", Extension: "pluxy/claude", State: cred.StateReauth, Account: route.Account{
		Priority: 1, Models: []route.ModelEntry{{Name: "claude-opus-5-5"}},
	},
		Reason: "the provider refused the sign-in", Credential: protocol.Credential{Kind: protocol.CredentialOAuth}}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	codex := codextest.New(t)
	base, _, logs := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": dir,
		"extension":       map[string]any{"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json")},
		"extensions": map[string]any{"pluxy/codex": map[string]any{"accounts": []any{map[string]any{
			"id": "codex-a", "models": []string{"gpt-6.1-sol", "claude-opus-5-5"},
			"settings":   map[string]any{"base_url": codex.URL},
			"credential": map[string]any{"kind": "api_key", "api_key": codex.IssueToken("text")},
		}}}},
	}, "-bundled", bundledRegistry(t, map[string]string{"pluxy/codex": filepath.Join("codex", "pluxy-codex")}))
	logs.waitFor(t, "config revision 1 active")
	installBundled(t, base, "pluxy/codex")

	resp := postPath(t, context.Background(), base, "/v1/messages", clientKey, `{"model":"claude-opus-5-5","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var b explainBody
	_ = json.Unmarshal(raw, &b)
	if resp.StatusCode == http.StatusOK || b.Error.Pluxy == nil {
		t.Fatalf("status %d, %s; want an error that explains", resp.StatusCode, raw)
	}
	if l := b.Error.Pluxy.LeftOut; len(l) != 1 || l[0].State != "needs_login" {
		t.Errorf("left_out = %+v, want the Claude login as needs_login", l)
	}
	var msg struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &msg)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
	if want := `no account can serve model "claude-opus-5-5": every account that serves it needs a new sign-in`; msg.Error.Message != want {
		t.Errorf("message = %q, want %q", msg.Error.Message, want)
	}
	if n := len(codex.Requests()); n != 0 {
		t.Errorf("Codex got %d requests; the name stays on Claude while its login waits", n)
	}
}

func TestDisabledFreeCodexLoginKeepsProModelOnClaude(t *testing.T) {
	t.Parallel()
	var claudeCalls atomic.Int32
	claude := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		claudeCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_ok","type":"message","role":"assistant","model":"gpt-6.1-sol","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":3}}`)
	}))
	t.Cleanup(claude.Close)
	codex := codextest.New(t)

	dir := filepath.Join(t.TempDir(), "credentials")
	store, err := cred.Open(cred.FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{"id_token": idTokenWithPlan("codex-free", "free")})
	if _, err := store.Create(cred.Record{
		ID: "codex-free", Extension: "pluxy/codex", State: cred.StateActive,
		Account:    route.Account{Priority: 1, Settings: json.RawMessage(`{"base_url":"` + codex.URL + `"}`)},
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: codex.IssueToken("text"), Data: data},
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	base, _, logs := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": dir,
		"extension": map[string]any{"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"), "accounts": []any{
			map[string]any{"id": "claude-a", "priority": 0, "models": []string{"gpt-6.1-sol"},
				"settings": map[string]any{"base_url": claude.URL}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-ant-api-e2e"}},
		}},
		"extensions": map[string]any{"pluxy/codex": map[string]any{"accounts": []any{}}},
	}, "-bundled", bundledRegistry(t, map[string]string{"pluxy/codex": filepath.Join("codex", "pluxy-codex")}))
	logs.waitFor(t, "config revision 1 active")
	installBundled(t, base, "pluxy/codex")

	const body = `{"model":"gpt-6.1-sol","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`
	ask := func(when string) {
		t.Helper()
		resp := postPath(t, context.Background(), base, "/v1/messages", clientKey, body)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Pluxy-Provider") != "pluxy/claude" {
			t.Errorf("%s: status %d, provider %q, body %s; want Claude's 200", when, resp.StatusCode, resp.Header.Get("X-Pluxy-Provider"), raw)
		}
	}

	ask("with the free Codex login in service")
	if n := claudeCalls.Load(); n != 1 {
		t.Errorf("Claude got %d requests, want 1", n)
	}
	if n := len(codex.Requests()); n != 0 {
		t.Errorf("Codex got %d requests, want none: its free list does not name gpt-6.1-sol", n)
	}

	if code := manage(t, base, http.MethodPatch, "/accounts/codex-free", map[string]any{"disabled": true}, nil); code != http.StatusOK {
		t.Fatalf("disabling the Codex login: status %d", code)
	}
	ask("with the free Codex login disabled")
	if n := claudeCalls.Load(); n != 2 {
		t.Errorf("Claude got %d requests after disabling Codex, want 2", n)
	}
	if n := len(codex.Requests()); n != 0 {
		t.Errorf("Codex got %d requests while held, want none", n)
	}
}

func idTokenWithPlan(account, plan string) string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]string{"alg": "none"}) + "." + enc(map[string]any{
		"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": account, "chatgpt_plan_type": plan},
	}) + ".x"
}
