package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestStreamedChatBodyAsksForUsage(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"absent", `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`, `{"include_usage":true}`},
		{"null", `{"model":"m","stream":true,"stream_options":null,"messages":[{"role":"user","content":"hi"}]}`, `{"include_usage":true}`},
		{"other field", `{"model":"m","stream":true,"stream_options":{"a":1},"messages":[{"role":"user","content":"hi"}]}`, `{"a":1,"include_usage":true}`},
		{"false", `{"model":"m","stream":true,"stream_options":{"include_usage":false},"messages":[{"role":"user","content":"hi"}]}`, `{"include_usage":true}`},
		{"not streamed", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, ``},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, tr, err := upstreamBody(chatRequest(t, c.body), llm.FormatOpenAIChat, settings{})
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				StreamOptions json.RawMessage `json:"stream_options"`
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if c.want == "" {
				if got.StreamOptions != nil {
					t.Errorf("stream_options = %s, want none", got.StreamOptions)
				}
			} else if string(got.StreamOptions) != c.want {
				t.Errorf("stream_options = %s, want %s", got.StreamOptions, c.want)
			}
			if !tr.Passthrough {
				t.Error("the body was reported as translated, want passthrough")
			}
		})
	}
}
