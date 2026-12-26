package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/sdktest"
)

func upstreamForEveryHost(t *testing.T) *sdktest.AnyHostServer {
	t.Helper()
	up := sdktest.AnyHost(t)
	original := client
	client = sdk.NewClient(sdk.TuneTransport(up.Tune))
	t.Cleanup(func() { client = original })
	return up
}

func largeTurn() []byte {
	return []byte(`{"model":"gpt-5.5","stream":true,"input":"` + strings.Repeat("the same words ", 4000) + `"}`)
}

func TestLargeTurnsGoToOpenAICompressed(t *testing.T) {
	subscription := account{token: "t", subscription: true}
	body := largeTurn()
	for name, tc := range map[string]struct {
		account account
		base    string
		want    string
	}{
		"subscription":                    {subscription, "", "zstd"},
		"subscription, address spelled":   {subscription, "https://ChatGPT.com:443/backend-api/codex/", "zstd"},
		"subscription, other base_url":    {subscription, "https://gateway.example/backend-api/codex", ""},
		"subscription, other port":        {subscription, "https://chatgpt.com:8443/backend-api/codex", ""},
		"subscription, look-alike host":   {subscription, "https://chatgpt.com.evil.x/backend-api/codex", ""},
		"subscription, OpenAI's API host": {subscription, "https://api.openai.com/v1", "zstd"},
		"API key":                         {account{token: "sk"}, "", "zstd"},
		"API key, address spelled":        {account{token: "sk"}, "https://API.openai.com:443/v1/", "zstd"},
		"API key, other base_url":         {account{token: "sk"}, "https://gateway.example/v1", ""},
		"API key, look-alike host":        {account{token: "sk"}, "https://api.openai.com.evil.x/v1", ""},
		"API key at ChatGPT":              {account{token: "sk"}, defaultSubscriptionBaseURL, ""},
		"Sign in with ChatGPT":            {account{token: "t", siwc: true}, "", "zstd"},
		"Sign in with ChatGPT at ChatGPT": {account{token: "t", siwc: true}, defaultSubscriptionBaseURL, ""},
	} {
		t.Run(name, func(t *testing.T) {
			up := upstreamForEveryHost(t)
			resp, err := post(context.Background(), llm.Request{}, &upstreamRequest{body: body}, body, settings{BaseURL: tc.base}, tc.account)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := up.Last(); got.Encoding != tc.want || string(got.Body) != string(body) {
				t.Fatalf("%s: Content-Encoding %q, want %q; body unchanged: %v", got.Host, got.Encoding, tc.want, string(got.Body) == string(body))
			}
		})
	}
}

type failingReplies struct{ http.RoundTripper }

func (f failingReplies) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := f.RoundTripper.RoundTrip(req)
	if err == nil {
		resp.StatusCode = http.StatusInternalServerError
	}
	return resp, err
}

func TestCompactionIsNotCompressed(t *testing.T) {
	up := upstreamForEveryHost(t)
	call := sdk.Call{ID: "c", Request: llm.Request{Model: "gpt-5.5", Native: &llm.Native{Body: json.RawMessage(largeTurn())}},
		Account: protocol.Account{ID: "codex", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t"}}}
	client.Transport = failingReplies{client.Transport}
	if err := compact(context.Background(), call, &sdk.Stream{}); err == nil {
		t.Fatal("a refused compaction returned no error")
	}
	if got := up.Last(); got.Host != "chatgpt.com" || got.Encoding != "" || len(got.Body) < 60000 {
		t.Fatalf("%s got %d bytes with Content-Encoding %q, want the plain body at chatgpt.com", got.Host, len(got.Body), got.Encoding)
	}
}
