package e2e

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/kimi/kimitest"
	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestProviderAPIKeyLogin(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"openai-compatible", "xai", "kimi"} {
		t.Run(provider, func(t *testing.T) {
			var settings any
			input := map[string]string{}
			var key, model, reason string
			var verify func()
			switch provider {
			case "openai-compatible":
				key = "made-up-compatible-key"
				model = "gpt-test"
				var calls, models atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
					if r.URL.Path == "/v1/models" && r.Method == "GET" {
						models.Add(1)
						if tok != key {
							w.WriteHeader(401)
							json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "Incorrect API key provided: " + tok}})
							return
						}
						json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{}})
						return
					}
					if r.URL.Path != "/v1/chat/completions" || tok != key {
						http.NotFound(w, r)
						return
					}
					calls.Add(1)
					kimitest.JSONText(w, "Hello")
				}))
				defer srv.Close()
				input["base_url"] = srv.URL + "/v1/"
				reason = "Incorrect API key provided"
				verify = func() {
					if calls.Load() != 2 || models.Load() < 3 {
						t.Errorf("upstream: %d chats, %d model reads; want 2 chats and at least 3 model reads (two successful logins and one refusal)", calls.Load(), models.Load())
					}
				}
			case "xai":
				srv := xaitest.New(t)
				key, settings, model, reason = srv.Key(), srv.Settings(), "grok-4.7", "Incorrect API key provided"
				verify = func() {
					if len(srv.Requests()) != 1 || srv.ModelRequests() < 2 {
						t.Errorf("upstream: %d calls, %d model reads", len(srv.Requests()), srv.ModelRequests())
					}
				}
			case "kimi":
				srv := kimitest.New(t)
				key, _ = srv.Grant()
				settings, model, reason = srv.Settings(), "kimi-k2.8", "Invalid Authentication"
				verify = func() {
					if len(srv.Requests()) != 1 {
						t.Errorf("upstream: %d calls", len(srv.Requests()))
					}
				}
			}
			manifest := filepath.Join(binDir, provider, "pluxy-extension.json")
			if provider == "openai-compatible" {
				manifest = filepath.Join(binDir, "pluxy-extension.json")
			}
			base, configPath, logs := runCoreArgs(t, map[string]any{
				"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
				"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
				"extension":       map[string]any{"manifest": manifest, "accounts": []any{}},
			})
			var methods struct {
				Extensions []struct {
					Extension string
					Methods   []protocol.LoginMethod
				}
			}
			var raw json.RawMessage
			code := manage(t, base, "GET", "/login-methods", nil, &raw)
			if code != 200 {
				t.Fatalf("login methods: %d", code)
			}
			if err := json.Unmarshal(raw, &methods); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, ext := range methods.Extensions {
				for _, m := range ext.Methods {
					if m.Method == "api_key" {
						found = true
						secret := false
						for _, in := range m.Inputs {
							if in.Name == "api_key" {
								secret = in.Secret
							}
						}
						if !secret {
							t.Error("API-key input is not secret")
						}
					}
				}
			}
			if !found {
				t.Error("GET /login-methods has no api_key method")
			}
			secretFree := func(raw []byte) {
				t.Helper()
				if strings.Contains(string(raw), key) || strings.Contains(string(raw), "made-up-rejected-key") {
					t.Fatal("management reply leaked a key")
				}
			}
			login := func(path, id, k string) loginReply {
				t.Helper()
				in := map[string]string{"api_key": "  " + k + "  "}
				if path == "/accounts" {
					for n, v := range input {
						in[n] = v
					}
				}
				body := map[string]any{"method": "api_key", "input": in}
				if path == "/accounts" {
					body["id"] = id
					body["settings"] = settings
				}
				var raw json.RawMessage
				code := manage(t, base, "POST", path, body, &raw)
				secretFree(raw)
				if code != 202 {
					t.Fatalf("starting api_key login: %d %s", code, raw)
				}
				var l loginReply
				json.Unmarshal(raw, &l)
				deadline := time.Now().Add(10 * time.Second)
				for l.Login.State == "pending" && time.Now().Before(deadline) {
					time.Sleep(20 * time.Millisecond)
					manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &raw)
					secretFree(raw)
					json.Unmarshal(raw, &l)
				}
				return l
			}
			l := login("/accounts", "good", key)
			if l.Login.State != "done" {
				t.Fatalf("valid key login: %+v", l.Login)
			}
			if body := askOK(t, base, model); !strings.Contains(body, "Hello") {
				t.Fatalf("chat: %s", body)
			}
			if provider == "openai-compatible" {
				l = login("/accounts/good/login", "", key)
				if l.Login.State != "done" {
					t.Fatalf("re-login with key alone: %+v", l.Login)
				}
				askOK(t, base, model)
			}
			l = login("/accounts", "bad", "made-up-rejected-key")
			if l.Login.State != "failed" || l.Login.Error == nil || !strings.Contains(l.Login.Error.Message, reason) {
				t.Fatalf("bad key login: %+v", l.Login)
			}
			manage(t, base, "GET", "/accounts", nil, &raw)
			secretFree(raw)
			var accounts struct{ Accounts []accountView }
			json.Unmarshal(raw, &accounts)
			if len(accounts.Accounts) != 1 || accounts.Accounts[0].ID != "good" {
				t.Fatalf("accounts: %s", raw)
			}
			files := 0
			err := filepath.WalkDir(filepath.Dir(configPath), func(path string, entry fs.DirEntry, err error) error {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				if err != nil {
					return err
				}
				if entry.IsDir() {
					return nil
				}
				raw, err := private.ReadFile(path)
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				if err != nil && strings.Contains(entry.Name(), ".tmp-") {
					return nil
				}
				if err != nil {
					return err
				}
				files++
				secretFree(raw)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if files == 0 {
				t.Fatal("no config files inspected")
			}
			verify()
			logs.settle(t, base)
			logs.mu.Lock()
			all := strings.Join(logs.lines, "\n")
			logs.mu.Unlock()
			secretFree([]byte(all))
		})
	}
}

func TestOpenAICompatibleChatOnlyHostSignsInAndAnswers(t *testing.T) {
	t.Parallel()
	var chats atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions" {
			chats.Add(1)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"local-model","choices":[{"index":0,"message":{"role":"assistant","content":"Hello from a chat-only server"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(up.Close)
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension":       map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": []any{}},
	})
	var raw json.RawMessage
	body := map[string]any{"id": "local", "method": "api_key", "input": map[string]string{"api_key": "made-up-local-key"},
		"settings": map[string]string{"base_url": up.URL + "/v1", "wire_api": "chat"}}
	if code := manage(t, base, "POST", "/accounts", body, &raw); code != 202 {
		t.Fatalf("starting the sign-in: %d %s", code, raw)
	}
	var l loginReply
	_ = json.Unmarshal(raw, &l)
	for deadline := time.Now().Add(10 * time.Second); l.Login.State == "pending" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &raw)
		_ = json.Unmarshal(raw, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("a host with no /models: sign-in %+v", l.Login)
	}
	if reply := askOK(t, base, "local-model"); !strings.Contains(reply, "Hello from a chat-only server") || chats.Load() != 1 {
		t.Fatalf("chat: %s after %d upstream chats", reply, chats.Load())
	}
}
