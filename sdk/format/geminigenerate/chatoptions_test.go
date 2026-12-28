package geminigenerate_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func encodeChat(t *testing.T, model, fields string, opts geminigenerate.EncodeOptions) (map[string]any, []string) {
	t.Helper()
	req, err := openaichat.ParseRequest([]byte(`{"model":"` + model + `","messages":[{"role":"user","content":"hi"}],` + fields + `}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := geminigenerate.EncodeRequestWith(req, opts)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	paths := (&llm.Translation{Losses: losses}).DroppedPaths()
	slices.Sort(paths)
	return out, paths
}

func wantMember(t *testing.T, body map[string]any, name, want string) {
	t.Helper()
	var expected any
	if want != "" {
		if err := json.Unmarshal([]byte(want), &expected); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(body[name], expected) {
		got, _ := json.Marshal(body[name])
		t.Errorf("%s = %s, want %s", name, got, want)
	}
}

func wantDropped(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("dropped = %v, want %v", got, want)
	}
}

func TestChatGeminiGenerationOptions(t *testing.T) {
	cases := []struct {
		name, fields, config string
		dropped              []string
	}{
		{"top_k", `"top_k":40`, `{"topK":40}`, nil},
		{"top_k not a whole number", `"top_k":"40"`, "", []string{"top_k"}},
		{"modalities", `"modalities":["text","image","audio"]`, `{"responseModalities":["TEXT","IMAGE","AUDIO"]}`, nil},
		{"unknown modality", `"modalities":["image","video"]`, `{"responseModalities":["IMAGE"]}`, []string{"modalities[1]"}},
		{"no known modality", `"modalities":["video"]`, "", []string{"modalities"}},
		{"image_config", `"image_config":{"aspect_ratio":"16:9","image_size":"2K"}`,
			`{"imageConfig":{"aspectRatio":"16:9","imageSize":"2K"}}`, nil},
		{"image_config with more", `"image_config":{"aspect_ratio":"1:1","quality":"high"}`,
			`{"imageConfig":{"aspectRatio":"1:1"}}`, []string{"image_config.quality"}},
		{"generationConfig", `"generationConfig":{"seed":7,"media_resolution":"MEDIA_RESOLUTION_LOW","speechConfig":{"languageCode":"en-US"}}`,
			`{"seed":7,"mediaResolution":"MEDIA_RESOLUTION_LOW","speechConfig":{"languageCode":"en-US"}}`, nil},
		{"own fields win over generationConfig",
			`"temperature":0.2,"top_k":5,"image_config":{"aspect_ratio":"16:9"},"generationConfig":{"temperature":0.9,"top_k":50,"imageConfig":{"aspectRatio":"1:1","imageSize":"4K"}}`,
			`{"temperature":0.2,"topK":5,"imageConfig":{"aspectRatio":"16:9","imageSize":"4K"}}`,
			[]string{"generationConfig.imageConfig.aspectRatio", "generationConfig.temperature", "generationConfig.topK"}},
		{"response_format wins over generationConfig",
			`"response_format":{"type":"json_schema","json_schema":{"name":"a","schema":{"type":"object"}}},"generationConfig":{"responseSchema":{"type":"STRING"}}`,
			`{"responseMimeType":"application/json","responseJsonSchema":{"type":"object"}}`, []string{"generationConfig.responseSchema"}},
		{"null candidate count", `"generationConfig":{"candidateCount":null,"seed":7}`, `{"seed":7}`, nil},
		{"generationConfig not an object", `"generationConfig":3`, "", []string{"generationConfig"}},
		{"unmapped fields stay lost", `"seed":1,"top_k":2`, `{"topK":2}`, []string{"seed"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body, dropped := encodeChat(t, "gemini-2.5-flash", c.fields, geminigenerate.EncodeOptions{})
			wantMember(t, body, "generationConfig", c.config)
			wantDropped(t, dropped, c.dropped...)
		})
	}
}

func TestChatGenerationConfigCandidateCountFollowsTheRulesForN(t *testing.T) {
	enabled := geminigenerate.EncodeOptions{CandidateCount: true}
	for _, count := range []string{`3`, `3.0`, `3e0`, `"3"`} {
		t.Run(count, func(t *testing.T) {
			fields := `"generationConfig":{"candidateCount":` + count + `}`
			body, dropped := encodeChat(t, "gemini-2.5-flash", fields, enabled)
			wantMember(t, body, "generationConfig", `{"candidateCount":3}`)
			wantDropped(t, dropped)

			body, dropped = encodeChat(t, "gemini-2.5-flash", fields, geminigenerate.EncodeOptions{})
			wantMember(t, body, "generationConfig", "")
			wantDropped(t, dropped, "generationConfig.candidateCount")

			body, dropped = encodeChat(t, "gemini-1.0-pro", fields, enabled)
			wantMember(t, body, "generationConfig", "")
			wantDropped(t, dropped, "generationConfig.candidateCount")

			body, dropped = encodeChat(t, "gemini-2.5-flash", `"n":2,`+fields, enabled)
			wantMember(t, body, "generationConfig", `{"candidateCount":2}`)
			wantDropped(t, dropped, "generationConfig.candidateCount")
		})
	}
	for _, count := range []string{`9e0`, `1.5`, `0`, `true`} {
		t.Run(count, func(t *testing.T) {
			fields := `"generationConfig":{"candidate_count":` + count + `}`
			body, dropped := encodeChat(t, "gemini-2.5-flash", fields, enabled)
			wantMember(t, body, "generationConfig", "")
			wantDropped(t, dropped, "generationConfig.candidateCount")
		})
	}
}

func TestChatGoogleExtras(t *testing.T) {
	cases := []struct {
		name, model, fields, config, cached string
		dropped                             []string
	}{
		{"documented body", "gemini-3.8-flash",
			`"extra_body":{"google":{"thinking_config":{"thinking_level":"high","include_thoughts":true},"cached_content":"cachedContents/abc"}}`,
			`{"thinkingConfig":{"thinkingLevel":"high","includeThoughts":true}}`, `"cachedContents/abc"`, nil},
		{"top-level google", "gemini-2.5-flash",
			`"google":{"thinking_config":{"thinking_budget":2048,"include_thoughts":false},"cached_content":"cachedContents/abc"}`,
			`{"thinkingConfig":{"thinkingBudget":2048,"includeThoughts":false}}`, `"cachedContents/abc"`, nil},
		{"camelCase", "gemini-2.5-flash", `"extra_body":{"google":{"thinkingConfig":{"includeThoughts":true}}}`,
			`{"thinkingConfig":{"includeThoughts":true}}`, "", nil},
		{"budget over the model's range", "gemini-2.5-flash", `"extra_body":{"google":{"thinking_config":{"thinking_budget":99999}}}`,
			`{"thinkingConfig":{"thinkingBudget":24576,"includeThoughts":true}}`, "", nil},
		{"level on a budget model", "gemini-2.5-flash", `"extra_body":{"google":{"thinking_config":{"thinking_level":"low"}}}`,
			`{"thinkingConfig":{"thinkingBudget":1024,"includeThoughts":true}}`, "", nil},
		{"budget on a level model", "gemini-3.8-flash", `"extra_body":{"google":{"thinking_config":{"thinking_budget":8192}}}`,
			`{"thinkingConfig":{"thinkingLevel":"medium","includeThoughts":true}}`, "", nil},
		{"level and budget", "gemini-3.8-flash", `"extra_body":{"google":{"thinking_config":{"thinking_level":"low","thinking_budget":9}}}`,
			`{"thinkingConfig":{"thinkingLevel":"low","includeThoughts":true}}`, "",
			[]string{"extra_body.google.thinking_config.thinking_budget"}},
		{"over generationConfig", "gemini-3.8-flash",
			`"extra_body":{"google":{"thinking_config":{"thinking_level":"low"}}},"generationConfig":{"thinkingConfig":{"thinkingBudget":100}}`,
			`{"thinkingConfig":{"thinkingLevel":"low","includeThoughts":true}}`, "",
			[]string{"generationConfig.thinkingConfig.thinkingBudget"}},
		{"other extras stay lost", "gemini-2.5-flash",
			`"extra_body":{"google":{"cached_content":"cachedContents/abc","safety_settings":[]},"other":1}`,
			"", `"cachedContents/abc"`, []string{"extra_body.google.safety_settings", "extra_body.other"}},
		{"nothing understood", "gemini-2.5-flash", `"extra_body":{"google":{"safety_settings":[]}}`, "", "", []string{"extra_body"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body, dropped := encodeChat(t, c.model, c.fields, geminigenerate.EncodeOptions{})
			wantMember(t, body, "generationConfig", c.config)
			wantMember(t, body, "cachedContent", c.cached)
			wantDropped(t, dropped, c.dropped...)
		})
	}
}

func TestChatReasoningEffortAndSuffixWinOverGoogleThinkingConfig(t *testing.T) {
	for _, c := range []struct{ name, effort, suffix, config string }{
		{"reasoning_effort", "high", "", `{"thinkingLevel":"high","includeThoughts":false}`},
		{"suffix over reasoning_effort", "high", "medium", `{"thinkingLevel":"medium","includeThoughts":false}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			req, err := openaichat.ParseRequest([]byte(`{"model":"gemini-3.8-flash","messages":[{"role":"user","content":"hi"}],
				"reasoning_effort":"` + c.effort + `","extra_body":{"google":{"thinking_config":{"thinking_level":"low","include_thoughts":false}}}}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Options.ThinkingSuffix = c.suffix
			body, _, err := geminigenerate.EncodeRequestWith(req, geminigenerate.EncodeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			effort := c.effort
			if c.suffix != "" {
				effort = c.suffix
			}
			body, _, _, err = geminigenerate.ApplyEffortReport(body, req.Model, effort)
			if err != nil {
				t.Fatal(err)
			}
			body, losses, _, err := geminigenerate.ApplySummary(body, req.Model, req)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				GenerationConfig map[string]any `json:"generationConfig"`
			}
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			wantMember(t, got.GenerationConfig, "thinkingConfig", c.config)
			wantDropped(t, (&llm.Translation{Losses: losses}).DroppedPaths(), "generationConfig.thinkingConfig")
		})
	}
}

func TestChatGoogleToolObjects(t *testing.T) {
	all := geminigenerate.EncodeOptions{WebSearch: true, CodeExecution: true}
	function := `{"type":"function","function":{"name":"f"}}`
	cases := []struct {
		name, model, fields, tools string
		opts                       geminigenerate.EncodeOptions
		dropped                    []string
	}{
		{"keyed objects", "gemini-3.8-flash", `"tools":[{"google_search":{"timeRangeFilter":{}}},{"code_execution":{}},{"url_context":{}}]`,
			`[{"googleSearch":{"timeRangeFilter":{}}},{"codeExecution":{}},{"urlContext":{}}]`, all, nil},
		{"typed objects", "gemini-3.8-flash", `"tools":[{"type":"google_search"},{"type":"code_execution"},{"type":"url_context"}]`,
			`[{"googleSearch":{}},{"codeExecution":{}},{"urlContext":{}}]`, all, nil},
		{"extra members stay lost", "gemini-3.8-flash", `"tools":[{"type":"url_context","url_context":{},"mode":"x"}]`,
			`[{"urlContext":{}}]`, all, []string{"tools[0].mode"}},
		{"host takes none", "gemini-3.8-flash", `"tools":[{"google_search":{}},{"code_execution":{}},{"url_context":{}}]`,
			"", geminigenerate.EncodeOptions{}, []string{"tools[0]", "tools[1]", "tools[2]"}},
		{"model takes none", "gemini-embedding-001", `"tools":[{"google_search":{}},{"code_execution":{}},{"url_context":{}}]`,
			"", all, []string{"tools[0]", "tools[1]", "tools[2]"}},
		{"beside function tools", "gemini-3.8-flash", `"tools":[` + function + `,{"google_search":{}},{"code_execution":{}},{"url_context":{}}]`,
			`[{"functionDeclarations":[{"name":"f"}]}]`, all, []string{"tools[1]", "tools[2]", "tools[3]"}},
		{"structured output before Gemini 3", "gemini-2.5-flash",
			`"response_format":{"type":"json_object"},"tools":[{"url_context":{}}]`, "", all, []string{"tools[0]"}},
		{"code beside URL context on Vertex", "gemini-3.8-flash", `"tools":[{"url_context":{}},{"code_execution":{}}]`,
			`[{"urlContext":{}}]`, geminigenerate.EncodeOptions{WebSearch: true, CodeExecution: true, Vertex: true}, []string{"tools[1]"}},
		{"google_search with web_search_options sends one search", "gemini-3.8-flash",
			`"web_search_options":{},"tools":[{"google_search":{"a":1}}]`, `[{"googleSearch":{"a":1}}]`, all, nil},
		{"unknown tool", "gemini-3.8-flash", `"tools":[{"type":"file_search"}]`, "", all, []string{"tools[0]"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body, dropped := encodeChat(t, c.model, c.fields, c.opts)
			wantMember(t, body, "tools", c.tools)
			wantDropped(t, dropped, c.dropped...)
		})
	}
}

func TestStrictToolsFromMessagesAndResponsesAreValidated(t *testing.T) {
	messages, err := anthropicmessages.ParseRequest([]byte(`{"model":"gemini-2.5-flash","max_tokens":10,
		"messages":[{"role":"user","content":"hi"}],"tools":[{"name":"f","strict":true,"input_schema":{"type":"object"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	responses, err := openairesponses.ParseRequest([]byte(`{"model":"gemini-2.5-flash","input":"hi",
		"tools":[{"type":"function","name":"f","strict":true,"parameters":{"type":"object"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []llm.Request{messages, responses} {
		body, losses, err := geminigenerate.EncodeRequestWith(req, geminigenerate.EncodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		wantMember(t, got, "toolConfig", `{"functionCallingConfig":{"mode":"VALIDATED"}}`)
		wantDropped(t, (&llm.Translation{Losses: losses}).DroppedPaths())
	}
}

func TestChatStrictToolsAreValidated(t *testing.T) {
	strict := `"tools":[{"type":"function","function":{"name":"f","strict":true}}]`
	cases := []struct {
		name, fields, mode string
		dropped            []string
	}{
		{"no tool choice", strict, "VALIDATED", nil},
		{"auto", strict + `,"tool_choice":"auto"`, "VALIDATED", nil},
		{"required", strict + `,"tool_choice":"required"`, "ANY", []string{"tools[0].strict"}},
		{"none", strict + `,"tool_choice":"none"`, "NONE", []string{"tools[0].strict"}},
		{"not strict", `"tools":[{"type":"function","function":{"name":"f","strict":false}}]`, "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body, dropped := encodeChat(t, "gemini-2.5-flash", c.fields, geminigenerate.EncodeOptions{})
			want := ""
			if c.mode != "" {
				want = `{"functionCallingConfig":{"mode":"` + c.mode + `"}}`
			}
			wantMember(t, body, "toolConfig", want)
			wantDropped(t, dropped, c.dropped...)
		})
	}
}
