package server

import (
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestModelListGivesDiscoveringToolsLevelsAndInputs(t *testing.T) {
	h := listedHandler(t,
		protocol.Model{ID: "big-reasoner", ContextLength: 400000, MaxCompletionTokens: 128000,
			Capabilities: &protocol.ModelCapabilities{Reasoning: true, Vision: true, ReasoningLevels: []string{"low", "medium", "high"}}},
		protocol.Model{ID: "listed-inputs", InputModalities: []string{"TEXT", "IMAGE", "AUDIO"}},
		protocol.Model{ID: "text-only", Capabilities: &protocol.ModelCapabilities{Tools: true}},
		protocol.Model{ID: "plain"},
	)
	for _, path := range []string{"/v1/models", "/v1/models/big-reasoner"} {
		m := openAIEntries(t, h, path, "omp/1.0")["big-reasoner"]
		sameJSON(t, path+" supported_reasoning_levels", m["supported_reasoning_levels"], `["low","medium","high"]`)
		sameJSON(t, path+" input_modalities", m["input_modalities"], `["text","image"]`)
		sameJSON(t, path+" context_length", m["context_length"], `400000`)
		sameJSON(t, path+" max_output_tokens", m["max_output_tokens"], `128000`)
	}
	all := openAIEntries(t, h, "/v1/models", "omp/1.0")
	sameJSON(t, "listed input_modalities", all["listed-inputs"]["input_modalities"], `["text","image","audio"]`)
	sameJSON(t, "text-only input_modalities", all["text-only"]["input_modalities"], `["text"]`)
	for _, id := range []string{"listed-inputs", "text-only", "plain"} {
		if v, ok := all[id]["supported_reasoning_levels"]; ok {
			t.Errorf("%s lists supported_reasoning_levels %s without reasoning levels", id, v)
		}
	}
	if v, ok := all["plain"]["input_modalities"]; ok {
		t.Errorf("a model pluxy knows nothing about lists input_modalities %s", v)
	}
}
