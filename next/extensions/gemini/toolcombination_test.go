package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestBuiltInToolsBesideFunctionTools(t *testing.T) {
	parseResponses := func(model, extra string) llm.Request {
		req, err := openairesponses.ParseRequest([]byte(`{
			"model":"` + model + `",
			"input":"what is the news in Oslo",
			"tools":[
				{"type":"function","name":"get_weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}},
				{"type":"web_search"}
			]` + extra + `
		}`))
		if err != nil {
			t.Fatal(err)
		}
		return roundTripReq(t, req)
	}
	parseMessages := func(model, extra string) llm.Request {
		req, err := anthropicmessages.ParseRequest([]byte(`{
			"model":"` + model + `",
			"max_tokens":1024,
			"messages":[{"role":"user","content":"what is the news in Oslo"}],
			"tools":[
				{"name":"get_weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}},
				{"type":"web_search_20250305","name":"web_search"}
			]` + extra + `
		}`))
		if err != nil {
			t.Fatal(err)
		}
		return roundTripReq(t, req)
	}
	vertex := settings{Vertex: &vertexSettings{Project: "p", Location: "us-central1"}}
	for _, c := range []struct {
		name     string
		req      llm.Request
		s        settings
		combined bool
		mode     string
	}{
		{"responses on the Gemini API", parseResponses("gemini-4-hydrogen", ""), apiSettings, true, ""},
		{"messages on the Gemini API", parseMessages("gemini-3.1-pro-preview", ""), apiSettings, true, ""},
		{"auto choice becomes validated", parseResponses("gemini-4-hydrogen", `,"tool_choice":"auto"`), apiSettings, true, "VALIDATED"},
		{"required choice stays any", parseResponses("gemini-4-hydrogen", `,"tool_choice":"required"`), apiSettings, true, "ANY"},
		{"Gemini 2.5 keeps the old drop", parseResponses("gemini-2.5-flash", ""), apiSettings, false, ""},
		{"Vertex keeps the old drop", parseResponses("gemini-4-hydrogen", ""), vertex, false, ""},
		{"another host keeps the old drop", parseMessages("gemini-4-hydrogen", ""), customHost, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			body, tr, err := buildBodyOn(c.req, c.s)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Tools      []map[string]json.RawMessage `json:"tools"`
				ToolConfig struct {
					Include *bool `json:"includeServerSideToolInvocations"`
					Calling struct {
						Mode string `json:"mode"`
					} `json:"functionCallingConfig"`
				} `json:"toolConfig"`
			}
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			var functions, search bool
			for _, tool := range got.Tools {
				functions = functions || tool["functionDeclarations"] != nil
				search = search || tool["googleSearch"] != nil
			}
			if !functions {
				t.Errorf("no functionDeclarations in %s", body)
			}
			if search != c.combined {
				t.Errorf("googleSearch sent = %v, want %v: %s", search, c.combined, body)
			}
			if sent := got.ToolConfig.Include != nil && *got.ToolConfig.Include; sent != c.combined {
				t.Errorf("includeServerSideToolInvocations sent = %v, want %v: %s", sent, c.combined, body)
			}
			if got.ToolConfig.Calling.Mode != c.mode {
				t.Errorf("function calling mode = %q, want %q: %s", got.ToolConfig.Calling.Mode, c.mode, body)
			}
			dropped := slices.Contains(tr.DroppedPaths(), "tools[1]")
			if dropped == c.combined {
				t.Errorf("tools[1] dropped = %v with combined = %v: %+v", dropped, c.combined, tr.Losses)
			}
		})
	}
}

func TestBuiltInToolsBesideFunctionToolsWithCodeAndNoSearch(t *testing.T) {
	req, err := openairesponses.ParseRequest([]byte(`{
		"model":"gemini-4-hydrogen",
		"input":"compute",
		"tools":[
			{"type":"function","name":"get_weather","parameters":{"type":"object"}},
			{"type":"code_interpreter","container":{"type":"auto"}}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	body, tr, err := buildBodyOn(roundTripReq(t, req), apiSettings)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Tools      []map[string]json.RawMessage `json:"tools"`
		ToolConfig map[string]json.RawMessage   `json:"toolConfig"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Tools) != 2 || got.Tools[0]["functionDeclarations"] == nil || got.Tools[1]["codeExecution"] == nil {
		t.Errorf("tools = %v, want functionDeclarations and codeExecution: %s", got.Tools, body)
	}
	if string(got.ToolConfig["includeServerSideToolInvocations"]) != "true" {
		t.Errorf("toolConfig = %v, want includeServerSideToolInvocations", got.ToolConfig)
	}
	if tr.Dropped() {
		t.Errorf("unexpected losses: %+v", tr.Losses)
	}
}

func TestNoFlagWithoutBuiltInTools(t *testing.T) {
	req, err := openairesponses.ParseRequest([]byte(`{
		"model":"gemini-4-hydrogen",
		"input":"weather",
		"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object"}}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := buildBodyOn(roundTripReq(t, req), apiSettings)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ToolConfig json.RawMessage `json:"toolConfig"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.ToolConfig) != 0 {
		t.Errorf("toolConfig = %s, want omitted: %s", got.ToolConfig, body)
	}
}
