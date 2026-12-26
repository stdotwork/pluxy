package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestGeminiModelListPages(t *testing.T) {
	t.Parallel()
	var names []string
	for i := range 1005 {
		names = append(names, fmt.Sprintf("gemini-%04d", i))
	}
	h := modelsHandler(t, names...)
	page := func(t *testing.T, path string) (got []string, next string) {
		t.Helper()
		w := do(h, http.MethodGet, path, "", map[string]string{"X-Goog-Api-Key": "k"})
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", path, w.Code, w.Body)
		}
		var reply struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		for _, m := range reply.Models {
			got = append(got, strings.TrimPrefix(m.Name, "models/"))
		}
		return got, reply.NextPageToken
	}
	for _, base := range []string{"/v1beta/models", "/v1/models"} {
		t.Run(base, func(t *testing.T) {
			if got, next := page(t, base); !slices.Equal(got, names[:50]) || next == "" {
				t.Errorf("without pageSize: %d models, next %q; want the first 50 and a token", len(got), next)
			}
			if got, next := page(t, base+"?pageSize=0"); len(got) != 50 || next == "" {
				t.Errorf("pageSize=0: %d models, next %q; want the default", len(got), next)
			}
			if got, next := page(t, base+"?pageSize=5000"); !slices.Equal(got, names[:1000]) || next == "" {
				t.Errorf("pageSize over the limit: %d models, next %q; want 1000", len(got), next)
			}
			var all []string
			for token, pages := "", 0; ; pages++ {
				got, next := page(t, base+"?pageSize=400&pageToken="+token)
				all = append(all, got...)
				if next == "" {
					break
				}
				if pages > 3 {
					t.Fatal("the pages do not end")
				}
				token = next
			}
			if !slices.Equal(all, names) {
				t.Errorf("the pages hold %d models, want each of the %d once", len(all), len(names))
			}
			if got, next := page(t, base+"?pageSize=1000&pageToken=99999"); len(got) != 0 || next != "" {
				t.Errorf("a token past the end: %d models, next %q", len(got), next)
			}
		})
	}
	for _, query := range []string{"pageSize=-1", "pageSize=ten", "pageToken=abc", "pageToken=-2"} {
		w := do(h, http.MethodGet, "/v1beta/models?"+query, "", map[string]string{"X-Goog-Api-Key": "k"})
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"status":"INVALID_ARGUMENT"`) {
			t.Errorf("%s: status %d: %s", query, w.Code, w.Body)
		}
	}
}

func TestGeminiUnknownModelIsGooglesError(t *testing.T) {
	h := modelsHandler(t, "gemini-x")
	for _, path := range []string{"/v1beta/models/Gemini-X", "/v1/models/GEMINI-x"} {
		if w := do(h, http.MethodGet, path, "", map[string]string{"X-Goog-Api-Key": "k"}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"models/gemini-x"`) {
			t.Errorf("%s: status %d: %s; want gemini-x", path, w.Code, w.Body)
		}
	}
	for _, path := range []string{"/v1beta/models/nope", "/v1beta/models/models/nope", "/v1/models/nope"} {
		w := do(h, http.MethodGet, path, "", map[string]string{"X-Goog-Api-Key": "k"})
		var reply struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Status  string `json:"status"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatalf("%s: %v: %s", path, err, w.Body)
		}
		if w.Code != http.StatusNotFound || reply.Error.Code != 404 || reply.Error.Status != "NOT_FOUND" || reply.Error.Message != "models/nope is not found" {
			t.Errorf("%s: status %d: %s", path, w.Code, w.Body)
		}
	}
}

func TestGeminiModelIDWithAColon(t *testing.T) {
	var seen llm.Request
	h := testHandler(t, &Config{ClientKeys: []string{"k"}}, func(req llm.Request) []llm.Event {
		seen = req
		return hello(req)
	})
	w := do(h, http.MethodPost, "/v1beta/models/llama3:8b:generateContent", geminiHiBody, map[string]string{"X-Goog-Api-Key": "k"})
	if w.Code != http.StatusOK || seen.Model != "llama3:8b" {
		t.Errorf("generate: status %d, model %q: %s", w.Code, seen.Model, w.Body)
	}

	counting, counted1 := countHandler(t, counted(llm.FormatGeminiGenerate, 1, `{"totalTokens":1}`))
	if w := postCount(counting, "/v1beta/models/llama3:8b:countTokens", geminiHiBody); w.Code != http.StatusOK || (*counted1)[0].Model != "llama3:8b" {
		t.Errorf("count: status %d: %s", w.Code, w.Body)
	}

	embedding, _, embedded := endpointHandler(t, func(_ string, req llm.Request) []llm.Event {
		raw, _ := json.Marshal(llm.EndpointReply{ContentType: "application/json"})
		return []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: req.Native.Format, Raw: raw}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}
	})
	if w := postEndpoint(embedding, "/v1beta/models/nomic:v1.5:embedContent", `{"content":{"parts":[{"text":"hi"}]}}`, nil); w.Code != http.StatusOK || (*embedded)[0].Model != "nomic:v1.5" {
		t.Errorf("embed: status %d: %s", w.Code, w.Body)
	}
}
