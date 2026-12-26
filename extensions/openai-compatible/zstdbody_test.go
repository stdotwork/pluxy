package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/sdktest"
)

func TestOnlyOpenAIsResponsesEndpointGetsCompressedBodies(t *testing.T) {
	body := `{"model":"m","input":"` + strings.Repeat("the same words ", 4000) + `"}`
	for _, tc := range []struct{ base, wire, path, want string }{
		{"https://api.openai.com/v1", wireResponses, "/responses", "zstd"},
		{"https://API.openai.com:443/v1/", wireResponses, "/responses", "zstd"},
		{"https://api.openai.com/v1", wireResponses, "/responses/compact", ""},
		{"https://api.openai.com/v1", wireChat, "/chat/completions", ""},
		{"https://openrouter.ai/api/v1", wireResponses, "/responses", ""},
		{"https://api.x.ai/v1", wireResponses, "/responses", ""},
		{"https://api.openai.com.evil.x/v1", wireResponses, "/responses", ""},
	} {
		t.Run(tc.base+tc.path, func(t *testing.T) {
			up := sdktest.AnyHost(t)
			original := client
			client = sdk.NewClient(sdk.TuneTransport(up.Tune))
			t.Cleanup(func() { client = original })
			resp, err := postBody(context.Background(), sdk.Call{}, settings{BaseURL: tc.base}, wires[tc.wire], "sk", tc.path, []byte(body))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := up.Last(); got.Encoding != tc.want || string(got.Body) != body || resp.StatusCode != http.StatusOK {
				t.Errorf("Content-Encoding %q, want %q; body unchanged: %v", got.Encoding, tc.want, string(got.Body) == body)
			}
		})
	}
}
