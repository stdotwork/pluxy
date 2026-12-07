package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestModelsWithoutThinkingGetNoThinkingConfig(t *testing.T) {
	userItem := []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}}
	for _, model := range []string{"gemini-2.5-flash-preview-tts", "gemini-2.5-pro-preview-tts", "gemini-2.5-flash-image"} {
		body, tr, err := buildBody(llm.Request{Model: model, Items: userItem, Options: llm.Options{ReasoningEffort: "high"},
			Native: &llm.Native{Format: llm.FormatOpenAIChat}})
		if err != nil {
			t.Fatalf("%s: %v", model, err)
		}
		if strings.Contains(string(body), "thinkingConfig") {
			t.Errorf("%s body = %s, want no thinkingConfig", model, body)
		}
		if !slices.ContainsFunc(tr.Losses, func(l llm.Loss) bool { return l.Kind == llm.LossDropped && l.Path == "reasoning_effort" }) {
			t.Errorf("%s losses = %+v, want reasoning_effort dropped", model, tr.Losses)
		}
	}
}
