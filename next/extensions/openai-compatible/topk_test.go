package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestTopKAndModalitiesReachOnlyTheHostsThatDocumentThem(t *testing.T) {
	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"topK":40,"responseModalities":["IMAGE","TEXT"]}}`
	for _, tc := range []struct {
		name        string
		base        string
		wantTopK    bool
		wantModes   bool
		wantDropped []string
	}{
		{"openrouter", "https://openrouter.ai/api/v1", true, true, nil},
		{"together", "https://api.together.xyz/v1", true, false, []string{"generationConfig.responseModalities"}},
		{"fireworks", "https://api.fireworks.ai/inference/v1", true, false, []string{"generationConfig.responseModalities"}},
		{"deepinfra", "https://api.deepinfra.com/v1/openai", true, false, []string{"generationConfig.responseModalities"}},
		{"openai", "https://api.openai.com/v1", false, false, []string{"generationConfig.responseModalities", "generationConfig.topK"}},
		{"mistral", "https://api.mistral.ai/v1", false, false, []string{"generationConfig.responseModalities", "generationConfig.topK"}},
		{"unlisted host", "https://llm.example.com/v1", false, false, []string{"generationConfig.responseModalities", "generationConfig.topK"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := geminigenerate.ParseRequest("some/model", false, []byte(body))
			if err != nil {
				t.Fatal(err)
			}
			out, tr, err := upstreamBody(req, llm.FormatOpenAIChat, settings{BaseURL: tc.base})
			if err != nil {
				t.Fatal(err)
			}
			var sent struct {
				TopK       *int     `json:"top_k"`
				Modalities []string `json:"modalities"`
			}
			if err := json.Unmarshal(out, &sent); err != nil {
				t.Fatal(err)
			}
			if got := sent.TopK != nil && *sent.TopK == 40; got != tc.wantTopK {
				t.Errorf("top_k sent = %v, want %v (body %s)", got, tc.wantTopK, out)
			}
			if got := slices.Equal(sent.Modalities, []string{"image", "text"}); got != tc.wantModes {
				t.Errorf("modalities sent = %v, want %v (body %s)", got, tc.wantModes, out)
			}
			var dropped []string
			for _, l := range tr.Losses {
				if l.Kind == llm.LossDropped && (l.Path == "generationConfig.topK" || l.Path == "generationConfig.responseModalities") {
					dropped = append(dropped, l.Path)
				}
			}
			slices.Sort(dropped)
			if !slices.Equal(dropped, tc.wantDropped) {
				t.Errorf("dropped %v, want %v", dropped, tc.wantDropped)
			}
		})
	}
}
