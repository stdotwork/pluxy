package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/sdktest"
)

func TestTurnsAreCompressedOnlyForAProxyThatSaysItTakesZstd(t *testing.T) {
	body := `{"model":"grok-4.7","input":"` + strings.Repeat("the same words ", 4000) + `"}`
	for _, tc := range []struct {
		name, settings string
		target         target
		want           string
	}{
		{"advertised", `{"accept_request_encodings":["br","zstd"]}`, target{base: cliChatBaseURL, cli: true}, "zstd"},
		{"not advertised", `{"accept_request_encodings":[]}`, target{base: cliChatBaseURL, cli: true}, ""},
		{"settings without it", `{}`, target{base: cliChatBaseURL, cli: true}, ""},
		{"settings not read yet", "", target{base: cliChatBaseURL, cli: true}, ""},
		{"API key", `{"accept_request_encodings":["zstd"]}`, target{base: defaultBaseURL}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := sdktest.AnyHost(t)
			original, before := client, floors
			client, floors = sdk.NewClient(sdk.TuneTransport(up.Tune)), &floorCache{readings: map[string]floorReading{}, now: before.now}
			t.Cleanup(func() { client, floors = original, before })
			if tc.settings != "" {
				floors.learn(cliChatBaseURL, []byte(tc.settings))
				floors.markFailed(cliChatBaseURL)
			}
			resp, err := postResponses(context.Background(), tc.target, []byte(body), true, "")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := up.Last(); got.Encoding != tc.want || string(got.Body) != body {
				t.Errorf("Content-Encoding %q, want %q; body unchanged: %v", got.Encoding, tc.want, string(got.Body) == body)
			}
		})
	}
}
