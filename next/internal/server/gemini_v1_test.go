package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const geminiHiBody = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`

func do(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGeminiV1Routes(t *testing.T) {
	var seen llm.Request
	h := testHandler(t, &Config{ClientKeys: []string{"k"}}, func(req llm.Request) []llm.Event {
		seen = req
		return hello(req)
	})
	for _, c := range []struct {
		name, path, model string
		headers           map[string]string
		stream            bool
	}{
		{"generate with x-goog-api-key", "/v1/models/gemini-x:generateContent", "gemini-x", map[string]string{"X-Goog-Api-Key": "k"}, false},
		{"stream with the key parameter", "/v1/models/gemini-x:streamGenerateContent?alt=sse&key=k", "gemini-x", nil, true},
		{"model with a slash", "/v1/models/publisher/gemini-x:generateContent", "publisher/gemini-x", map[string]string{"Authorization": "Bearer k"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := do(h, http.MethodPost, c.path, geminiHiBody, c.headers)
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"text":"hi"`) || !strings.Contains(w.Body.String(), `"candidates"`) {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if seen.Model != c.model || seen.Stream != c.stream || seen.Native == nil || seen.Native.Format != llm.FormatGeminiGenerate {
				t.Errorf("request = %+v", seen)
			}
		})
	}
	w := do(h, http.MethodPost, "/v1/models/gemini-x:generateContent", geminiHiBody, nil)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"status":"UNAUTHENTICATED"`) {
		t.Errorf("without a key: status %d: %s", w.Code, w.Body)
	}
	w = do(h, http.MethodPost, "/v1/models/gemini-x:fooBar", geminiHiBody, map[string]string{"X-Goog-Api-Key": "k"})
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"status":"NOT_FOUND"`) {
		t.Errorf("unknown method: status %d: %s", w.Code, w.Body)
	}
}

func TestGeminiV1Interactions(t *testing.T) {
	h, _, seen := endpointHandlerOver(t, []route.Account{{ID: "a", Extension: "pluxy/gemini"}}, func(_ string, req llm.Request) []llm.Event {
		raw, _ := json.Marshal(llm.EndpointReply{ContentType: "application/json"})
		piece, _ := json.Marshal(`{"id":"int-1"}`)
		return []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: req.Native.Format, Raw: raw}},
			{Type: llm.EventNative, Raw: piece},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}
	})
	w := do(h, http.MethodPost, "/v1/interactions", `{"model":"models/gemini-x","input":"hi"}`, map[string]string{"X-Goog-Api-Key": "k"})
	if w.Code != http.StatusOK || w.Body.String() != `{"id":"int-1"}` {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if len(*seen) != 1 || (*seen)[0].Model != "gemini-x" || (*seen)[0].Native.Format != llm.FormatGeminiInteractions {
		t.Errorf("requests = %+v", *seen)
	}
}

func modelsHandler(t *testing.T, names ...string) http.Handler {
	t.Helper()
	account := route.Account{ID: "work"}
	for _, n := range names {
		account.Models = append(account.Models, route.ModelEntry{Name: n})
	}
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("a model list reached an account")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	router, err := route.New(route.Config{}, []route.Account{account}, gen, nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen}}, nil)
}

func TestV1ModelsShapeFollowsTheClient(t *testing.T) {
	h := modelsHandler(t, "gemini-x")
	for _, c := range []struct {
		name, path, want string
		headers          map[string]string
	}{
		{"x-goog-api-key", "/v1/models", `"models":[{`, map[string]string{"X-Goog-Api-Key": "k"}},
		{"key parameter", "/v1/models?key=k", `"models":[{`, nil},
		{"x-goog-api-client with a bearer key", "/v1/models", `"models":[{`, map[string]string{"Authorization": "Bearer k", "X-Goog-Api-Client": "google-genai-sdk/2.0.0 gl-go/go1.26"}},
		{"plain bearer key", "/v1/models", `"object":"list"`, map[string]string{"Authorization": "Bearer k"}},
		{"anthropic client", "/v1/models", `"has_more":false`, map[string]string{"X-Api-Key": "k", "Anthropic-Version": "2023-06-01"}},
		{"anthropic client that also names Google's library", "/v1/models", `"has_more":false`, map[string]string{"X-Api-Key": "k", "Anthropic-Version": "2023-06-01", "X-Goog-Api-Client": "gccl/1"}},
		{"google detail", "/v1/models/gemini-x", `"name":"models/gemini-x"`, map[string]string{"X-Goog-Api-Key": "k"}},
		{"openai detail", "/v1/models/gemini-x", `"object":"model"`, map[string]string{"Authorization": "Bearer k"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := do(h, http.MethodGet, c.path, "", c.headers)
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), c.want) {
				t.Errorf("status %d: %s; want %s", w.Code, w.Body, c.want)
			}
		})
	}
	w := do(h, http.MethodGet, "/v1/models", "", map[string]string{"X-Goog-Api-Key": "wrong"})
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"status":"UNAUTHENTICATED"`) {
		t.Errorf("a wrong Google key: status %d: %s", w.Code, w.Body)
	}
}
