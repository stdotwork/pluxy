package geminigenerate_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
)

const (
	searchCallPart     = `{"toolCall":{"toolType":"GOOGLE_SEARCH_WEB","args":{"queries":["news in Oslo today"]},"id":"a7b3k9p2"},"thoughtSignature":"CgdzZWFyY2g="}`
	searchResponsePart = `{"toolResponse":{"toolType":"GOOGLE_SEARCH_WEB","response":{"search_suggestions":"<div>Oslo</div>"},"id":"a7b3k9p2"}}`
	weatherCallPart    = `{"functionCall":{"name":"get_weather","args":{"city":"Oslo"},"id":"m4q8z1v6"},"thoughtSignature":"CgdmdW5jdGlvbg=="}`
	searchReply        = `{"candidates":[{"content":{"role":"model","parts":[` + searchCallPart + `,` + searchResponsePart + `,{"text":"Calm today."},` + weatherCallPart + `]},"finishReason":"STOP"}]}`
)

func repliedBlocks(t *testing.T) []map[string]any {
	t.Helper()
	events, err := geminigenerate.DecodeResponse([]byte(searchReply))
	if err != nil {
		t.Fatal(err)
	}
	var blocks []map[string]any
	for _, ev := range events {
		if ev.Type == llm.EventItemEnd && ev.Opaque != nil {
			blocks = append(blocks, map[string]any{"type": "thinking", "thinking": "", "signature": ev.Opaque.Data})
		}
	}
	return blocks
}

func replayRequest(t *testing.T, blocks []map[string]any, tools string) llm.Request {
	t.Helper()
	assistant := []any{blocks[0], blocks[1], map[string]any{"type": "text", "text": "Calm today."}, blocks[2],
		map[string]any{"type": "tool_use", "id": "m4q8z1v6", "name": "get_weather", "input": map[string]any{"city": "Oslo"}}}
	body, err := json.Marshal(map[string]any{
		"model": "gemini-4-hydrogen", "max_tokens": 100,
		"messages": []any{
			map[string]any{"role": "user", "content": "news in Oslo and its weather"},
			map[string]any{"role": "assistant", "content": assistant},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "m4q8z1v6", "content": "cold"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	body = []byte(strings.Replace(string(body), `"model"`, `"tools":`+tools+`,"model"`, 1))
	req, err := anthropicmessages.ParseRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

const searchAndWeather = `[{"name":"get_weather","input_schema":{"type":"object"}},{"type":"web_search_20250305","name":"web_search"}]`

func TestServerSideToolPartsSurviveATurn(t *testing.T) {
	blocks := repliedBlocks(t)
	if len(blocks) != 3 {
		t.Fatalf("reply carried %d opaque items, want 3 (the search call, its response, the function call's signature): %v", len(blocks), blocks)
	}
	body, _, err := geminigenerate.EncodeRequestWith(replayRequest(t, blocks, searchAndWeather), geminigenerate.EncodeOptions{WebSearch: true, ToolCombination: true})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Contents []struct {
			Role  string            `json:"role"`
			Parts []json.RawMessage `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	model := got.Contents[1]
	if model.Role != "model" || len(model.Parts) != 4 {
		t.Fatalf("model turn = %s, want the search call, its response, the text and the function call", body)
	}
	same := func(i int, want string) {
		t.Helper()
		var a, b any
		if json.Unmarshal(model.Parts[i], &a) != nil || json.Unmarshal([]byte(want), &b) != nil || !jsonEqual(a, b) {
			t.Errorf("part %d = %s, want %s", i, model.Parts[i], want)
		}
	}
	same(0, searchCallPart)
	same(1, searchResponsePart)
	same(2, `{"text":"Calm today."}`)
	same(3, weatherCallPart)
}

func TestServerSideToolPartsNeedTheCombination(t *testing.T) {
	blocks := repliedBlocks(t)
	for _, c := range []struct {
		name  string
		tools string
		opts  geminigenerate.EncodeOptions
	}{
		{"upstream that does not take it", searchAndWeather, geminigenerate.EncodeOptions{WebSearch: true}},
		{"request with no built-in tool", `[{"name":"get_weather","input_schema":{"type":"object"}}]`, geminigenerate.EncodeOptions{WebSearch: true, ToolCombination: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			body, losses, err := geminigenerate.EncodeRequestWith(replayRequest(t, blocks, c.tools), c.opts)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "toolCall") || strings.Contains(string(body), "toolResponse") {
				t.Errorf("body sends a server-side tool part: %s", body)
			}
			if !strings.Contains(string(body), "CgdmdW5jdGlvbg==") {
				t.Errorf("the function call lost its own signature: %s", body)
			}
			dropped := slices.DeleteFunc((&llm.Translation{Losses: losses}).DroppedPaths(), func(p string) bool { return strings.HasPrefix(p, "tools[") })
			if want := []string{"messages[1].content[0]", "messages[1].content[1]"}; !slices.Equal(dropped, want) {
				t.Errorf("dropped = %v, want the two server-side parts %v", dropped, want)
			}
		})
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
