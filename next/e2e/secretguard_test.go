package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	guardKey       = "sk-ant-api03-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEfGh"
	guardKeyAsName = "sk-ant-api03-ZyXwVuTsRqPoNmLkJiHgFfEeDdCcBbAa9876543210ZyXw"
	guardPrefixed  = "xsk-ant-api03-QqWwEeRrTtYyUuIiOoPpAaSsDdFfGgHhJjKkLlZzXx"
	guardRemoved   = "[key removed]"
)

type messagesUpstream struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	bodies []string
}

func newMessagesUpstream(t *testing.T) *messagesUpstream {
	t.Helper()
	u := &messagesUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.paths = append(u.paths, r.URL.Path)
		u.bodies = append(u.bodies, string(body))
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"Done."}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *messagesUpstream) received() ([]string, []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.paths...), append([]string(nil), u.bodies...)
}

func packSecretGuardRegistry(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "secret-guard")
	return filepath.Join(out, "bundled", "index.json")
}

func secretGuardCore(t *testing.T, index string, extension map[string]any) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	base, _, _ := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"packages": map[string]any{
			"dir":        filepath.Join(dir, "packages"),
			"registries": []any{map[string]any{"name": "test", "url": index}},
		},
		"extension": extension,
	})
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	return base, append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
}

func installSecretGuard(t *testing.T, env []string) {
	t.Helper()
	r := runCLIAgreeing(t, env, "ext", "install", "pluxy/secret-guard")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy/secret-guard ") || !strings.Contains(r.stdout, "active") {
		t.Fatalf("installing Secret guard from a packed registry: %s", r)
	}
}

func messagesAccount(u *messagesUpstream) map[string]any {
	return map[string]any{
		"manifest": filepath.Join(binDir, "pluxy-extension.json"),
		"accounts": []any{map[string]any{
			"id":         "messages-1",
			"models":     []string{"claude-test"},
			"settings":   map[string]any{"base_url": u.URL + "/v1", "wire_api": "messages"},
			"credential": map[string]any{"kind": "api_key", "api_key": "upstream-credential"},
		}},
	}
}

func TestSecretGuardRemovesKeysFromRequests(t *testing.T) {
	t.Parallel()
	index := packSecretGuardRegistry(t)

	t.Run("Messages and Chat requests", func(t *testing.T) {
		u := newMessagesUpstream(t)
		base, env := secretGuardCore(t, index, messagesAccount(u))
		installSecretGuard(t, env)

		sent := `{"model":"claude-test","max_tokens":64,"thinking":{"type":"adaptive"},"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},` +
			`"messages":[{"role":"user","content":[{"type":"text","text":"deploy with ` + guardKey + ` please"}]}]}`
		resp := postPath(t, context.Background(), base, "/v1/messages", clientKey, sent)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /v1/messages: status %d: %s", resp.StatusCode, raw)
		}
		paths, bodies := u.received()
		want := strings.Replace(sent, guardKey, guardRemoved, 1)
		if len(bodies) != 1 || paths[0] != "/v1/messages" || bodies[0] != want {
			t.Fatalf("upstream got %q on %q, want exactly the client's body with only the key replaced:\n%s", bodies, paths, want)
		}

		chat := `{"model":"claude-test","max_tokens":64,"messages":[{"role":"user","content":"use ` + guardKey + ` for the build"}]}`
		resp = postPath(t, context.Background(), base, "/v1/chat/completions", clientKey, chat)
		raw, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "Done.") {
			t.Fatalf("POST /v1/chat/completions: status %d: %s", resp.StatusCode, raw)
		}
		paths, bodies = u.received()
		if len(bodies) != 2 || paths[1] != "/v1/messages" || strings.Contains(bodies[1], guardKey) || !strings.Contains(bodies[1], "use "+guardRemoved+" for the build") {
			t.Fatalf("the translated request reached the upstream as %q on %q, want the key replaced by %s", bodies, paths, guardRemoved)
		}

		untouched := `{"model":"claude-test","max_tokens":64,"labels":{"` + guardKeyAsName + `":"a name, not a value"},` +
			`"messages":[{"role":"user","content":"a word ending in k: ` + guardPrefixed + `"}]}`
		resp = postPath(t, context.Background(), base, "/v1/messages", clientKey, untouched)
		raw, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /v1/messages: status %d: %s", resp.StatusCode, raw)
		}
		_, bodies = u.received()
		if len(bodies) != 3 || bodies[2] != untouched {
			t.Fatalf("a key used as an object key, and one after a word character, reached the upstream as %q, want the client's body unchanged", bodies[len(bodies)-1])
		}

		r := runCLI(t, env, "status")
		var row []string
		for _, line := range strings.Split(r.stdout, "\n") {
			if f := strings.Fields(line); len(f) >= 5 && f[0] == "pluxy/secret-guard" && f[1] == "sk-keys" {
				row = f
			}
		}
		if r.code != 0 || !strings.Contains(r.stdout, "PACKAGE") || row == nil {
			t.Fatalf("pluxy status has no sk-keys row for pluxy/secret-guard: %s", r)
		}
		if n, err := strconv.Atoi(row[4]); err != nil || n < 2 {
			t.Errorf("pluxy status counts %q matches for sk-keys, want at least the 2 keys removed above: %q", row[4], row)
		}

		var status struct {
			Rules []struct {
				Package string `json:"package"`
				Rules   []struct {
					Rule    string `json:"rule"`
					Matches int64  `json:"matches"`
				} `json:"rules"`
			} `json:"rules"`
		}
		if code := manage(t, base, "GET", "/status", nil, &status); code != http.StatusOK {
			t.Fatalf("GET /status: %d", code)
		}
		var matches int64
		for _, set := range status.Rules {
			if set.Package == "pluxy/secret-guard" {
				for _, rule := range set.Rules {
					if rule.Rule == "sk-keys" {
						matches = rule.Matches
					}
				}
			}
		}
		if matches < 2 {
			t.Errorf("GET /status lists %d matches for pluxy/secret-guard sk-keys, want at least 2: %+v", matches, status.Rules)
		}
	})

	t.Run("a Codex Responses WebSocket", func(t *testing.T) {
		u := newWSUpstream(t)
		_, env := secretGuardCore(t, index, map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "codex-1",
				"models":     []string{"gpt-test"},
				"settings":   map[string]any{"base_url": u.URL + "/v1", "websockets": true},
				"credential": map[string]any{"kind": "api_key", "api_key": "upstream-credential"},
			}},
		})
		installSecretGuard(t, env)
		base := ""
		for _, e := range env {
			if v, ok := strings.CutPrefix(e, "PLUXY_URL="); ok {
				base = v
			}
		}

		c := dialResponses(t, base)
		first := wsTurn(t, c, wsCreate("my key is "+guardKey+" ok", ""))
		if first["type"] != "response.completed" {
			t.Fatalf("first turn: %v", first)
		}
		second := wsTurn(t, c, wsCreate("and what did I say", responseID(first)))
		if second["type"] != "response.completed" {
			t.Fatalf("second turn: %v", second)
		}

		conns := u.connections()
		var sent []string
		for _, conn := range conns {
			for _, m := range conn.messages {
				b, _ := json.Marshal(m)
				sent = append(sent, string(b))
			}
		}
		if len(sent) != 2 {
			t.Fatalf("the upstream got %d turns over %d connections, want 2: %q", len(sent), len(conns), sent)
		}
		if !strings.Contains(sent[0], "my key is "+guardRemoved+" ok") {
			t.Errorf("the first turn reached the upstream as %s, want the key replaced by %s", sent[0], guardRemoved)
		}
		if !strings.Contains(sent[1], "and what did I say") {
			t.Errorf("the second turn reached the upstream as %s", sent[1])
		}
		for i, s := range sent {
			if strings.Contains(s, guardKey) {
				t.Errorf("turn %d reached the upstream with the key: %s", i+1, s)
			}
		}
	})
}

func TestSecretGuardRefusesRulesWithoutAFixedStartOrALimit(t *testing.T) {
	t.Parallel()
	packagesDir := t.TempDir()
	index := packSecretGuardRegistry(t)
	_, env := secretGuardCore(t, index, messagesAccount(newMessagesUpstream(t)))

	for _, c := range []struct {
		name, match string
		want        []string
	}{
		{"no fixed start", `[a-z]{3}secret`, []string{"(loose)", "must start with at least 3 fixed characters"}},
		{"no upper bound", `sk-[a-z]{20,}`, []string{"(loose)", "upper bound"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(packagesDir, strings.ReplaceAll(c.name, " ", "-"))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			manifest, _ := json.Marshal(map[string]any{
				"manifest_version": 2, "id": "acme/loose", "version": "1.0.0", "title": "Loose", "summary": "One loose rule.",
				"contributes": map[string]any{"rules": []any{map[string]any{"id": "loose", "phase": "request", "match": c.match, "replace": "x", "on_error": "refuse"}}},
			})
			if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), manifest, 0o644); err != nil {
				t.Fatal(err)
			}
			r := runCLIInAgreeing(t, packagesDir, env, "ext", "install", "./"+filepath.Base(dir))
			out := r.stdout + r.stderr
			if r.code == 0 {
				t.Fatalf("installing a package whose rule is %s succeeded: %s", c.match, r)
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("the refusal does not say %q: %s", w, r)
				}
			}
			r = runCLI(t, env, "ext", "list")
			if strings.Contains(r.stdout, "acme/loose") {
				t.Errorf("the refused package is listed: %s", r)
			}
		})
	}
}
