package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/sdktest"
)

func TestLargeBodiesGoToAnthropicCompressed(t *testing.T) {
	body := []byte(`{"model":"claude-sonnet-4-6","max_tokens":1,"messages":[{"role":"user","content":"` + strings.Repeat("the same words ", 4000) + `"}]}`)
	for base, want := range map[string]string{
		defaultBaseURL:                     "gzip",
		"https://API.Anthropic.com:443":    "gzip",
		"https://gateway.example":          "",
		"https://api.anthropic.com:8443":   "",
		"https://api.anthropic.com.evil.x": "",
	} {
		t.Run(base, func(t *testing.T) {
			up := sdktest.AnyHost(t)
			original := client
			client = sdk.NewClient(sdk.TuneTransport(up.Tune))
			t.Cleanup(func() { client = original })
			call := sdk.Call{ID: "c", Account: protocol.Account{ID: "claude",
				Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-test"}}}
			for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
				resp, err := post(context.Background(), call, settings{BaseURL: base}, path, body, false, false, &sdk.Stream{})
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				got := up.Last()
				if resp.StatusCode != http.StatusOK || got.Encoding != want || string(got.Body) != string(body) {
					t.Fatalf("%s: Content-Encoding %q, want %q; body unchanged: %v", path, got.Encoding, want, string(got.Body) == string(body))
				}
			}
		})
	}
}
