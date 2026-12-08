package main

import (
	"context"
	"encoding/json"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	pluxyUserAgent  = "pluxy-openai-compatible/" + version
	clientUserAgent = "claude-cli/2.1.0 (external, cli)"
)

type userAgentUpstream struct {
	*httptest.Server
	mu   sync.Mutex
	seen map[string]string
}

func newUserAgentUpstream(t *testing.T) *userAgentUpstream {
	t.Helper()
	u := &userAgentUpstream{seen: map[string]string{}}
	u.Server = httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		u.mu.Lock()
		u.seen[r.URL.Path] = r.Header.Get("User-Agent")
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			io.WriteString(w, `{"data":[{"id":"gpt-test"}]}`)
		case strings.HasSuffix(r.URL.Path, "/key"):
			io.WriteString(w, `{"data":{"limit":50,"limit_remaining":20,"usage":30,"is_free_tier":false}}`)
		case strings.HasSuffix(r.URL.Path, "/input_tokens"):
			io.WriteString(w, `{"object":"response.input_tokens","input_tokens":3}`)
		default:
			io.WriteString(w, `{"id":"c","object":"chat.completion","model":"gpt-test","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`)
		}
	})))
	t.Cleanup(u.Close)
	return u
}

func (u *userAgentUpstream) agent(path string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.seen[path]
}

func uaAccount(settings map[string]string, headers map[string]string) protocol.Account {
	raw, _ := json.Marshal(settings)
	return protocol.Account{
		ID:         "ua",
		Settings:   raw,
		Headers:    headers,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "made-up-ua-key"},
	}
}

func TestExtensionRequestsSendThePluxyUserAgent(t *testing.T) {
	up := newUserAgentUpstream(t)
	ctx := context.Background()

	if _, err := listModels(ctx, sdk.ModelsCall{ID: "1", Account: uaAccount(map[string]string{"base_url": up.URL + "/models-call"}, nil)}); err != nil {
		t.Fatal(err)
	}
	if got := up.agent("/models-call/models"); got != pluxyUserAgent {
		t.Errorf("models: User-Agent = %q, want %q", got, pluxyUserAgent)
	}

	if _, err := check(ctx, sdk.CheckCall{ID: "2", Account: uaAccount(map[string]string{"base_url": up.URL + "/check-call"}, nil)}); err != nil {
		t.Fatal(err)
	}
	if got := up.agent("/check-call/models"); got != pluxyUserAgent {
		t.Errorf("check: User-Agent = %q, want %q", got, pluxyUserAgent)
	}

	if _, err := quota(ctx, sdk.QuotaCall{ID: "3", Account: uaAccount(map[string]string{"base_url": up.URL + "/quota-call", "quota": "openrouter"}, nil)}); err != nil {
		t.Fatal(err)
	}
	if got := up.agent("/quota-call/api/v1/key"); got != pluxyUserAgent {
		t.Errorf("quota: User-Agent = %q, want %q", got, pluxyUserAgent)
	}

	login(ctx, sdk.LoginCall{Method: "api_key", Input: map[string]string{"api_key": "made-up-ua-key", "base_url": up.URL + "/login-call/"}}, nil)
	if got := up.agent("/login-call/models"); got != pluxyUserAgent {
		t.Errorf("login probe: User-Agent = %q, want %q", got, pluxyUserAgent)
	}
}

func TestCountTokensUserAgent(t *testing.T) {
	up := newUserAgentUpstream(t)
	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{"the client's User-Agent is forwarded", map[string]string{"user-agent": clientUserAgent}, clientUserAgent},
		{"no client User-Agent", nil, pluxyUserAgent},
		{"empty client User-Agent", map[string]string{"user-agent": ""}, pluxyUserAgent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "/" + strings.ReplaceAll(tc.name, " ", "-")
			settings := json.RawMessage(`{"base_url":"` + up.URL + path + `","wire_api":"responses"}`)
			call := compactCall(settings, "made-up-ua-key", "gpt-test", `{"model":"gpt-test","input":"hello"}`)
			call.Request.Native.Format = llm.FormatOpenAIResponsesInputTokens
			call.Request.Native.Headers = tc.headers
			if err := inputTokens(context.Background(), call, &compactRecorder{}); err != nil {
				t.Fatal(err)
			}
			if got := up.agent(path + "/responses/input_tokens"); got != tc.want {
				t.Errorf("User-Agent = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGenerateUserAgentAndAccountHeaders(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext := conformance.NewCore().Start(t, manifest, nil)
	up := newUserAgentUpstream(t)

	generate := func(t *testing.T, path string, headers map[string]string, native *llm.Native) {
		t.Helper()
		req := llm.Request{
			Model:  "gpt-test",
			Native: native,
			Items:  []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hello"}}}},
		}
		s := ext.Generate(context.Background(), uaAccount(map[string]string{"base_url": up.URL + path, "wire_api": "chat"}, headers), req)
		defer s.Close()
		for ev := s.Next(); ; ev = s.Next() {
			if ev.Type == llm.EventError {
				t.Fatalf("generate: %+v", ev.Error)
			}
			if ev.Terminal() {
				return
			}
		}
	}

	t.Run("the client's User-Agent is forwarded", func(t *testing.T) {
		generate(t, "/forwarded", nil, &llm.Native{Format: llm.FormatAnthropicMessages, Headers: map[string]string{"user-agent": clientUserAgent}})
		if got := up.agent("/forwarded/chat/completions"); got != clientUserAgent {
			t.Errorf("User-Agent = %q, want %q", got, clientUserAgent)
		}
	})
	t.Run("a client that sends none", func(t *testing.T) {
		generate(t, "/none", nil, nil)
		if got := up.agent("/none/chat/completions"); got != pluxyUserAgent {
			t.Errorf("User-Agent = %q, want %q", got, pluxyUserAgent)
		}
	})
	t.Run("the account's User-Agent wins over the client's", func(t *testing.T) {
		generate(t, "/account", map[string]string{"User-Agent": "account-agent/1"}, &llm.Native{Format: llm.FormatAnthropicMessages, Headers: map[string]string{"user-agent": clientUserAgent}})
		if got := up.agent("/account/chat/completions"); got != "account-agent/1" {
			t.Errorf("User-Agent = %q, want the account's", got)
		}
	})
	t.Run("the account's User-Agent wins on the extension's own requests", func(t *testing.T) {
		account := uaAccount(map[string]string{"base_url": up.URL + "/own"}, map[string]string{"User-Agent": "account-agent/2"})
		if res, err := ext.Check(context.Background(), account); err != nil || res == nil {
			t.Fatalf("check: %v %v", res, err)
		}
		if got := up.agent("/own/models"); got != "account-agent/2" {
			t.Errorf("User-Agent = %q, want the account's", got)
		}
	})
}
