package main

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

type wireWant struct {
	path string
	want any
}

const (
	wireImageData = "iVBORw0KGgo="
	wireWeather   = `{"city":"Oslo"}`
)

var wireTargets = []struct {
	format string
	model  string
	wants  []wireWant
}{
	{llm.FormatOpenAIChat, "test-model", []wireWant{
		{"messages.0.role", "user"},
		{"messages.0.content.0.text", "hello"},
		{"messages.0.content.1.image_url.url", "data:image/png;base64," + wireImageData},
		{"messages.1.tool_calls.0.id", "call_1"},
		{"messages.1.tool_calls.0.function.name", "get_weather"},
		{"messages.1.tool_calls.0.function.arguments", wireWeather},
		{"messages.2.role", "tool"},
		{"messages.2.tool_call_id", "call_1"},
		{"messages.2.content", "4C rain"},
		{"tools.0.function.name", "get_weather"},
		{"tools.0.function.parameters.properties.city.type", "string"},
		{"reasoning_effort", "high"},
	}},
	{llm.FormatOpenAIResponses, "test-model", []wireWant{
		{"input.0.role", "user"},
		{"input.0.content.0.text", "hello"},
		{"input.0.content.1.type", "input_image"},
		{"input.0.content.1.image_url", "data:image/png;base64," + wireImageData},
		{"input.1.type", "function_call"},
		{"input.1.call_id", "call_1"},
		{"input.1.name", "get_weather"},
		{"input.1.arguments", wireWeather},
		{"input.2.type", "function_call_output"},
		{"input.2.call_id", "call_1"},
		{"input.2.output", "4C rain"},
		{"tools.0.name", "get_weather"},
		{"tools.0.parameters.properties.city.type", "string"},
		{"reasoning.effort", "high"},
	}},
	{llm.FormatAnthropicMessages, "claude-sonnet-4-5", []wireWant{
		{"messages.0.role", "user"},
		{"messages.0.content.0.text", "hello"},
		{"messages.0.content.1.type", "image"},
		{"messages.0.content.1.source.media_type", "image/png"},
		{"messages.0.content.1.source.data", wireImageData},
		{"messages.1.role", "assistant"},
		{"messages.1.content.0.type", "tool_use"},
		{"messages.1.content.0.id", "call_1"},
		{"messages.1.content.0.name", "get_weather"},
		{"messages.1.content.0.input.city", "Oslo"},
		{"messages.2.content.0.type", "tool_result"},
		{"messages.2.content.0.tool_use_id", "call_1"},
		{"messages.2.content.0.content", "4C rain"},
		{"tools.0.name", "get_weather"},
		{"tools.0.input_schema.properties.city.type", "string"},
		{"thinking.type", "enabled"},
	}},
	{llm.FormatGeminiGenerate, "gemini-2.5-flash", []wireWant{
		{"contents.0.role", "user"},
		{"contents.0.parts.0.text", "hello"},
		{"contents.0.parts.1.inlineData.mimeType", "image/png"},
		{"contents.0.parts.1.inlineData.data", wireImageData},
		{"contents.1.role", "model"},
		{"contents.1.parts.0.functionCall.id", "call_1"},
		{"contents.1.parts.0.functionCall.name", "get_weather"},
		{"contents.1.parts.0.functionCall.args.city", "Oslo"},
		{"contents.2.parts.0.functionResponse.id", "call_1"},
		{"contents.2.parts.0.functionResponse.name", "get_weather"},
		{"contents.2.parts.0.functionResponse.response.result", "4C rain"},
		{"tools.0.functionDeclarations.0.name", "get_weather"},
		{"tools.0.functionDeclarations.0.parametersJsonSchema.properties.city.type", "string"},
		{"generationConfig.thinkingConfig.includeThoughts", true},
	}},
}

func wireRequest(source, model string) llm.Request {
	return llm.Request{
		Model: model,
		Items: []llm.Item{
			{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{
				{Type: llm.PartText, Text: "hello"},
				{Type: llm.PartImage, URL: "data:image/png;base64," + wireImageData},
			}},
			{Type: llm.ItemTypeToolCall, CallID: "call_1", Name: "get_weather", Arguments: wireWeather},
			{Type: llm.ItemTypeToolResult, CallID: "call_1", Name: "get_weather", Output: "4C rain"},
		},
		Tools: []llm.Tool{{
			Name:        "get_weather",
			Description: "weather",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}}}`),
		}},
		Options: llm.Options{ThinkingSuffix: "high"},
		Native:  &llm.Native{Format: source, Body: json.RawMessage(`{}`)},
	}
}

func TestBuildBodyTranslatesEveryWire(t *testing.T) {
	for _, source := range wireTargets {
		for _, target := range wireTargets {
			if source.format == target.format {
				continue
			}
			t.Run(source.format+" to "+target.format, func(t *testing.T) {
				body, tr, err := upstreamBody(wireRequest(source.format, target.model), target.format, settings{})
				if err != nil {
					t.Fatalf("upstreamBody: %v", err)
				}
				if tr.From != source.format || tr.To != target.format || tr.Passthrough {
					t.Fatalf("translation = %+v, want %s to %s without passthrough", tr, source.format, target.format)
				}
				if tr.Dropped() || len(tr.Losses) > 0 {
					t.Errorf("losses %+v, want none: the request holds nothing the format cannot carry", tr.Losses)
				}
				var doc any
				if err := json.Unmarshal(body, &doc); err != nil {
					t.Fatalf("body: %v: %s", err, body)
				}
				if got := wireLookup(doc, "model"); got != target.model {
					t.Errorf("model = %v, want %q", got, target.model)
				}
				for _, w := range target.wants {
					if got := wireLookup(doc, w.path); !reflect.DeepEqual(got, w.want) {
						t.Errorf("%s = %#v, want %#v\nbody: %s", w.path, got, w.want, body)
					}
				}
			})
		}
	}
}

func wireLookup(doc any, path string) any {
	for _, key := range strings.Split(path, ".") {
		switch v := doc.(type) {
		case map[string]any:
			doc = v[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) {
				return nil
			}
			doc = v[i]
		default:
			return nil
		}
	}
	return doc
}
