package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const officialSearchInstruction = "You are a search engine bot. You will be given a query from a user. Your task is to search the web for relevant information that will help the user. You MUST perform a web search. Do not respond or interact with the user, please respond as if they typed the query into a search bar."

func runGroundingCall(t *testing.T, req llm.Request) ([]byte, []llm.Event) {
	t.Helper()
	srv := agtest.New(t)
	var sent []byte
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		sent = upstream.Body
		agtest.StreamText(w, "ok")
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "grounding", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	var c collect
	if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c); err != nil {
		t.Fatalf("generateTo: %v", err)
	}
	return sent, c.events
}

func lossesOf(events []llm.Event) []llm.Loss {
	for _, ev := range events {
		if ev.Type == llm.EventResponseStart && ev.Response != nil && ev.Response.Translation != nil {
			return ev.Response.Translation.Losses
		}
	}
	return nil
}

func assertWebSearchEnvelope(t *testing.T, sent []byte, wantModel string, wantDomains []string, wantClientSystem string) {
	t.Helper()
	var env map[string]json.RawMessage
	if err := json.Unmarshal(sent, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if got, _ := stringOf(env["requestType"]); got != "web_search" {
		t.Errorf("requestType = %q, want %q", got, "web_search")
	}
	if _, has := env["requestId"]; has {
		t.Errorf("requestId present (%s), want omitted", env["requestId"])
	}
	if got, _ := stringOf(env["model"]); got != wantModel {
		t.Errorf("model = %q, want %q", got, wantModel)
	}
	if got, _ := stringOf(env["userAgent"]); got != "antigravity" {
		t.Errorf("userAgent = %q, want %q", got, "antigravity")
	}
	if got, _ := stringOf(env["project"]); got != agtest.Project {
		t.Errorf("project = %q, want %q", got, agtest.Project)
	}

	reqMap, ok := object(env["request"])
	if !ok {
		t.Fatalf("missing request object in envelope: %s", sent)
	}
	if _, has := reqMap["sessionId"]; has {
		t.Errorf("request.sessionId present (%s), want omitted", reqMap["sessionId"])
	}

	wantGS := map[string]any{
		"enhancedContent": map[string]any{
			"imageSearch": map[string]any{"maxResultCount": 5},
		},
	}
	if len(wantDomains) > 0 {
		wantGS["includedDomains"] = wantDomains
	}
	wantTools, _ := json.Marshal([]any{map[string]any{"googleSearch": wantGS}})
	if !sameJSON(t, string(reqMap["tools"]), string(wantTools)) {
		t.Errorf("request.tools =\n %s\nwant\n %s", reqMap["tools"], wantTools)
	}

	var si struct {
		Role  string `json:"role"`
		Parts []struct {
			Text string `json:"text"`
		} `json:"parts"`
	}
	if err := json.Unmarshal(reqMap["systemInstruction"], &si); err != nil {
		t.Fatalf("unmarshal systemInstruction: %v", err)
	}
	if wantClientSystem == "" {
		if si.Role != "user" {
			t.Errorf("systemInstruction.role = %q, want %q", si.Role, "user")
		}
		if len(si.Parts) != 1 || si.Parts[0].Text != officialSearchInstruction {
			t.Errorf("systemInstruction.parts = %+v, want only officialSearchInstruction", si.Parts)
		}
	} else {
		if len(si.Parts) != 2 || si.Parts[0].Text != officialSearchInstruction || si.Parts[1].Text != wantClientSystem {
			t.Errorf("systemInstruction.parts = %+v, want [officialSearchInstruction, %q]", si.Parts, wantClientSystem)
		}
	}
}

func TestAnthropicWebSearchGroundingRequest(t *testing.T) {
	body := `{
		"model": "gemini-3.8-flash-high",
		"max_tokens": 1024,
		"system": "Answer in one sentence.",
		"messages": [{"role": "user", "content": "latest go release"}],
		"tools": [{
			"type": "web_search_20250305",
			"name": "web_search",
			"allowed_domains": ["go.dev", "pkg.go.dev"],
			"blocked_domains": ["spam.example"],
			"max_uses": 3
		}]
	}`
	req, err := anthropicmessages.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	sent, events := runGroundingCall(t, req)
	assertWebSearchEnvelope(t, sent, "gemini-3.8-flash-high", []string{"go.dev", "pkg.go.dev"}, "Answer in one sentence.")

	var paths []string
	for _, l := range lossesOf(events) {
		paths = append(paths, l.Path)
	}
	if slices.Contains(paths, "tools[0].allowed_domains") {
		t.Errorf("unexpected allowed_domains loss in %v", paths)
	}
	if !slices.Contains(paths, "tools[0].max_uses") || !slices.Contains(paths, "tools[0].blocked_domains") {
		t.Errorf("losses = %v, want max_uses and blocked_domains preserved", paths)
	}
}

func TestOpenAIResponsesWebSearchGroundingRequest(t *testing.T) {
	body := `{
		"model": "gemini-3.8-flash-high",
		"instructions": "Be brief.",
		"input": "latest go release",
		"tools": [{
			"type": "web_search",
			"filters": {
				"allowed_domains": ["go.dev"],
				"blocked_domains": ["spam.example"]
			}
		}]
	}`
	req, err := openairesponses.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	sent, events := runGroundingCall(t, req)
	assertWebSearchEnvelope(t, sent, "gemini-3.8-flash-high", []string{"go.dev"}, "Be brief.")

	var paths []string
	for _, l := range lossesOf(events) {
		paths = append(paths, l.Path)
	}
	if slices.Contains(paths, "tools[0].filters.allowed_domains") {
		t.Errorf("unexpected filters.allowed_domains loss in %v", paths)
	}
	if !slices.Contains(paths, "tools[0].filters.blocked_domains") {
		t.Errorf("losses = %v, want filters.blocked_domains preserved", paths)
	}

	noSystemBody := `{
		"model": "gemini-3.8-flash-high",
		"input": "latest go release",
		"tools": [{"type": "web_search"}]
	}`
	noSysReq, err := openairesponses.ParseRequest([]byte(noSystemBody))
	if err != nil {
		t.Fatal(err)
	}
	sentNoSys, _ := runGroundingCall(t, noSysReq)
	assertWebSearchEnvelope(t, sentNoSys, "gemini-3.8-flash-high", nil, "")
}

func TestClaudeWebSearchIsDroppedAndStaysAgent(t *testing.T) {
	body := `{
		"model": "claude-sonnet-4-6",
		"max_tokens": 1024,
		"system": "Be helpful.",
		"messages": [{"role": "user", "content": "latest go release"}],
		"tools": [{"type": "web_search_20250305", "name": "web_search"}]
	}`
	req, err := anthropicmessages.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	sent, events := runGroundingCall(t, req)

	var env map[string]json.RawMessage
	if err := json.Unmarshal(sent, &env); err != nil {
		t.Fatal(err)
	}
	if got, _ := stringOf(env["requestType"]); got != "agent" {
		t.Errorf("requestType = %q, want %q", got, "agent")
	}
	if id, _ := stringOf(env["requestId"]); !strings.HasPrefix(id, "agent-") {
		t.Errorf("requestId = %q, want agent- prefix", id)
	}
	reqMap, _ := object(env["request"])
	if sid, _ := stringOf(reqMap["sessionId"]); sid == "" {
		t.Errorf("request.sessionId missing, want present")
	}
	if _, has := reqMap["tools"]; has {
		t.Errorf("request.tools = %s, want omitted", reqMap["tools"])
	}
	if strings.Contains(string(reqMap["systemInstruction"]), officialSearchInstruction) {
		t.Errorf("systemInstruction unexpectedly contains search instruction: %s", reqMap["systemInstruction"])
	}

	var droppedTool bool
	for _, l := range lossesOf(events) {
		if l.Kind == llm.LossDropped && l.Path == "tools[0]" {
			droppedTool = true
		}
	}
	if !droppedTool {
		t.Errorf("losses = %+v, want dropped loss at tools[0]", lossesOf(events))
	}
}

func TestNativeGeminiPassthroughGoogleSearchUnchanged(t *testing.T) {
	nativeBody := `{"contents":[{"role":"user","parts":[{"text":"latest go release"}]}],"tools":[{"googleSearch":{}}]}`
	req := llm.Request{
		Model:  "gemini-3.8-flash-high",
		Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(nativeBody)},
	}
	sent, _ := runGroundingCall(t, req)

	var env map[string]json.RawMessage
	if err := json.Unmarshal(sent, &env); err != nil {
		t.Fatal(err)
	}
	if got, _ := stringOf(env["requestType"]); got != "agent" {
		t.Errorf("requestType = %q, want %q", got, "agent")
	}
	if id, _ := stringOf(env["requestId"]); !strings.HasPrefix(id, "agent-") {
		t.Errorf("requestId = %q, want agent- prefix", id)
	}
	reqMap, _ := object(env["request"])
	if sid, _ := stringOf(reqMap["sessionId"]); sid == "" {
		t.Errorf("request.sessionId missing, want present")
	}
	if !sameJSON(t, string(reqMap["tools"]), `[{"googleSearch":{}}]`) {
		t.Errorf("request.tools = %s, want unchanged [{\"googleSearch\":{}}]", reqMap["tools"])
	}
	if _, has := reqMap["systemInstruction"]; has {
		t.Errorf("systemInstruction = %s, want omitted", reqMap["systemInstruction"])
	}
}

func TestImageModelWithWebSearchKeepsImageGenRequestType(t *testing.T) {
	body := `{
		"model": "gemini-3.1-flash-image",
		"input": "draw a cat",
		"tools": [{"type": "web_search"}]
	}`
	req, err := openairesponses.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	sent, events := runGroundingCall(t, req)

	var env map[string]json.RawMessage
	if err := json.Unmarshal(sent, &env); err != nil {
		t.Fatal(err)
	}
	if got, _ := stringOf(env["requestType"]); got != "image_gen" {
		t.Errorf("requestType = %q, want %q", got, "image_gen")
	}
	if id, _ := stringOf(env["requestId"]); !strings.HasPrefix(id, "image_gen/") {
		t.Errorf("requestId = %q, want image_gen/ prefix", id)
	}
	assertSearchDropped(t, env, events)
}

func assertSearchDropped(t *testing.T, env map[string]json.RawMessage, events []llm.Event) {
	t.Helper()
	reqMap, _ := object(env["request"])
	if _, has := reqMap["tools"]; has {
		t.Errorf("request.tools = %s, want omitted", reqMap["tools"])
	}
	if strings.Contains(string(reqMap["systemInstruction"]), "search engine bot") {
		t.Errorf("systemInstruction carries the search instruction: %s", reqMap["systemInstruction"])
	}
	for _, l := range lossesOf(events) {
		if l.Kind == llm.LossDropped && l.Path == "tools[0]" {
			return
		}
	}
	t.Errorf("losses = %+v, want the web search tool dropped at tools[0]", lossesOf(events))
}

func TestToolChoiceNoneSendsNoSearch(t *testing.T) {
	body := `{
		"model": "gemini-3.8-flash-high",
		"input": "latest go release",
		"tool_choice": "none",
		"tools": [{"type": "web_search"}]
	}`
	req, err := openairesponses.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	sent, events := runGroundingCall(t, req)
	var env map[string]json.RawMessage
	if err := json.Unmarshal(sent, &env); err != nil {
		t.Fatal(err)
	}
	if got, _ := stringOf(env["requestType"]); got != "agent" {
		t.Errorf("requestType = %q, want %q", got, "agent")
	}
	assertSearchDropped(t, env, events)
}

func TestSeveralSearchToolsSendOneGoogleSearch(t *testing.T) {
	for _, tc := range []struct {
		name        string
		tools       string
		wantTool    string
		wantCleared bool
	}{
		{"all list domains",
			`[{"type":"web_search_20250305","name":"web_search","allowed_domains":["a.com"]},{"type":"web_search_20260209","name":"web_search_2","allowed_domains":["b.com","a.com"]}]`,
			`[{"googleSearch":{"enhancedContent":{"imageSearch":{"maxResultCount":5}},"includedDomains":["a.com","b.com"]}}]`, true},
		{"one lists none",
			`[{"type":"web_search_20250305","name":"web_search","allowed_domains":["a.com"]},{"type":"web_search_20260209","name":"web_search_2"}]`,
			`[{"googleSearch":{"enhancedContent":{"imageSearch":{"maxResultCount":5}}}}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"gemini-3.8-flash-high","max_tokens":1024,"messages":[{"role":"user","content":"latest go release"}],"tools":` + tc.tools + `}`
			req, err := anthropicmessages.ParseRequest([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			sent, events := runGroundingCall(t, req)
			var env map[string]json.RawMessage
			if err := json.Unmarshal(sent, &env); err != nil {
				t.Fatal(err)
			}
			reqMap, _ := object(env["request"])
			if !sameJSON(t, string(reqMap["tools"]), tc.wantTool) {
				t.Errorf("request.tools = %s, want %s", reqMap["tools"], tc.wantTool)
			}
			var domainLoss bool
			for _, l := range lossesOf(events) {
				if strings.HasSuffix(l.Path, "allowed_domains") {
					domainLoss = true
				}
			}
			if domainLoss == tc.wantCleared {
				t.Errorf("allowed_domains loss reported = %v, want %v; losses %+v", domainLoss, !tc.wantCleared, lossesOf(events))
			}
		})
	}
}

func TestGroundedReplyCarriesCitationsAndSources(t *testing.T) {
	body := `{
		"model": "gemini-3.8-flash-high",
		"input": "what is example.com",
		"tools": [{"type": "web_search"}]
	}`
	req, err := openairesponses.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}

	srv := agtest.New(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(upstream.Body), `"requestType":"web_search"`) && strings.Contains(string(upstream.Body), `"googleSearch"`) {
			_, _ = w.Write([]byte(`{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"Hello world"}]},"finishReason":"STOP","groundingMetadata":{"webSearchQueries":["example"],"groundingChunks":[{"web":{"uri":"https://example.com/a","title":"A"}}],"groundingSupports":[{"segment":{"startIndex":0,"endIndex":11,"text":"Hello world"},"groundingChunkIndices":[0]}]}}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2},"modelVersion":"gemini-3.8-flash-high"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"Hello world"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2},"modelVersion":"gemini-3.8-flash-high"}}`))
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "grounding", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	var c collect
	if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c); err != nil {
		t.Fatalf("generateTo: %v", err)
	}
	events := c.events

	var gotCitations []llm.Citation
	var gotSources []llm.Source
	for _, ev := range events {
		if ev.Type == llm.EventItemEnd && len(ev.Citations) > 0 {
			gotCitations = append(gotCitations, ev.Citations...)
		}
		if ev.Type == llm.EventFinish && len(ev.Sources) > 0 {
			gotSources = append(gotSources, ev.Sources...)
		}
	}
	if len(gotCitations) != 1 || gotCitations[0].URL != "https://example.com/a" || gotCitations[0].Title != "A" ||
		gotCitations[0].StartIndex == nil || *gotCitations[0].StartIndex != 0 ||
		gotCitations[0].EndIndex == nil || *gotCitations[0].EndIndex != 11 {
		t.Errorf("citations = %+v, want one citation for https://example.com/a [0,11]", gotCitations)
	}
	if len(gotSources) != 1 || gotSources[0].URL != "https://example.com/a" || gotSources[0].Title != "A" {
		t.Errorf("sources = %+v, want one source for https://example.com/a", gotSources)
	}

	agg := openairesponses.NewAggregator(req)
	for _, ev := range events {
		agg.Add(ev)
	}
	rendered, err := agg.Response()
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Text        string `json:"text"`
				Annotations []struct {
					Type       string `json:"type"`
					URL        string `json:"url"`
					Title      string `json:"title"`
					StartIndex int    `json:"start_index"`
					EndIndex   int    `json:"end_index"`
				} `json:"annotations"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rendered, &resp); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, item := range resp.Output {
		for _, c := range item.Content {
			for _, a := range c.Annotations {
				if a.Type == "url_citation" && a.URL == "https://example.com/a" && a.Title == "A" && a.StartIndex == 0 && a.EndIndex == 11 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Errorf("rendered Responses output missing url_citation: %s", rendered)
	}
}

func TestPulledImageMetadataDrivesEnvelopeAndSearch(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)

	srv := agtest.New(t)
	srv.ModelsReply = `{
		"models": {
			"gemini-3-flash-canvas": {"displayName": "Gemini 3 Flash Canvas"},
			"gemini-3-flash-reimage": {"displayName": "Gemini 3 Flash Imagery"}
		},
		"imageGenerationModelIds": ["gemini-3-flash-canvas"]
	}`
	var sent []byte
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		sent = upstream.Body
		agtest.StreamText(w, "ok")
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "pulled-image", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	if _, err := listModels(context.Background(), sdk.ModelsCall{Account: account}); err != nil {
		t.Fatalf("listModels: %v", err)
	}

	call := func(t *testing.T, req llm.Request) (map[string]json.RawMessage, []llm.Event) {
		t.Helper()
		sent = nil
		var c collect
		if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c); err != nil {
			t.Fatalf("generateTo: %v", err)
		}
		var env map[string]json.RawMessage
		if err := json.Unmarshal(sent, &env); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		return env, c.events
	}

	t.Run("listed model without image in id uses image_gen", func(t *testing.T) {
		req, err := openairesponses.ParseRequest([]byte(`{
			"model": "gemini-3-flash-canvas",
			"input": "draw a cat"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		env, _ := call(t, req)
		if got, _ := stringOf(env["requestType"]); got != "image_gen" {
			t.Errorf("requestType = %q, want %q", got, "image_gen")
		}
		if id, _ := stringOf(env["requestId"]); !strings.HasPrefix(id, "image_gen/") || !strings.HasSuffix(id, "/12") {
			t.Errorf("requestId = %q, want image_gen/<ms>/<uuid>/12", id)
		}
	})

	t.Run("listed model without image in id drops web search", func(t *testing.T) {
		req, err := openairesponses.ParseRequest([]byte(`{
			"model": "gemini-3-flash-canvas",
			"input": "draw a cat",
			"tools": [{"type": "web_search"}]
		}`))
		if err != nil {
			t.Fatal(err)
		}
		env, events := call(t, req)
		if got, _ := stringOf(env["requestType"]); got != "image_gen" {
			t.Errorf("requestType = %q, want %q", got, "image_gen")
		}
		if id, _ := stringOf(env["requestId"]); !strings.HasPrefix(id, "image_gen/") {
			t.Errorf("requestId = %q, want image_gen/ prefix", id)
		}
		assertSearchDropped(t, env, events)
	})

	t.Run("unlisted model with image in id uses agent", func(t *testing.T) {
		req, err := openairesponses.ParseRequest([]byte(`{
			"model": "gemini-3-flash-reimage",
			"input": "describe this"
		}`))
		if err != nil {
			t.Fatal(err)
		}
		env, _ := call(t, req)
		if got, _ := stringOf(env["requestType"]); got != "agent" {
			t.Errorf("requestType = %q, want %q", got, "agent")
		}
		if id, _ := stringOf(env["requestId"]); !strings.HasPrefix(id, "agent-") {
			t.Errorf("requestId = %q, want agent- prefix", id)
		}
	})

	t.Run("unlisted model with image in id allows web search", func(t *testing.T) {
		req, err := openairesponses.ParseRequest([]byte(`{
			"model": "gemini-3-flash-reimage",
			"input": "latest go release",
			"tools": [{"type": "web_search"}]
		}`))
		if err != nil {
			t.Fatal(err)
		}
		env, _ := call(t, req)
		if got, _ := stringOf(env["requestType"]); got != "web_search" {
			t.Errorf("requestType = %q, want %q", got, "web_search")
		}
	})
}

func TestImageModelWithoutPulledListFallsBackToTheID(t *testing.T) {
	srv := agtest.New(t)
	var sent []byte
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		sent = upstream.Body
		agtest.StreamText(w, "ok")
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "never-listed", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	for model, want := range map[string]string{
		"gemini-3-pro-image":     "image_gen",
		"gemini-3.1-flash-image": "image_gen",
		"gemini-3-flash-canvas":  "agent",
	} {
		t.Run(model, func(t *testing.T) {
			sent = nil
			req, err := openairesponses.ParseRequest([]byte(`{"model":"` + model + `","input":"draw a cat"}`))
			if err != nil {
				t.Fatal(err)
			}
			var c collect
			if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c); err != nil {
				t.Fatalf("generateTo: %v", err)
			}
			var env map[string]json.RawMessage
			if err := json.Unmarshal(sent, &env); err != nil {
				t.Fatalf("unmarshal envelope: %v", err)
			}
			if got, _ := stringOf(env["requestType"]); got != want {
				t.Errorf("requestType = %q, want %q", got, want)
			}
		})
	}
}
