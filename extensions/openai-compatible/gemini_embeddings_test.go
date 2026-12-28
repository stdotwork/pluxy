package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type embedBodyRec struct {
	format      string
	contentType string
	pieces      []string
	finished    bool
	usage       *llm.Usage
}

func (r *embedBodyRec) StartBody(format, contentType string) error {
	return r.StartReply(format, llm.EndpointReply{ContentType: contentType})
}

func (r *embedBodyRec) StartReply(format string, reply llm.EndpointReply) error {
	r.format = format
	r.contentType = reply.ContentType
	return nil
}

func (r *embedBodyRec) Body(chunk string) error {
	r.pieces = append(r.pieces, chunk)
	return nil
}

func (r *embedBodyRec) Finish(_ llm.Finish, usage *llm.Usage) error {
	r.finished = true
	r.usage = usage
	return nil
}

func (r *embedBodyRec) body() string {
	return strings.Join(r.pieces, "")
}

func (r *embedBodyRec) checkChunks(t *testing.T) {
	t.Helper()
	if len(r.pieces) < 2 {
		t.Fatalf("pieces = %d, want >= 2", len(r.pieces))
	}
	for i, p := range r.pieces {
		if len(p) > embeddingBodyChunkSize {
			t.Errorf("piece[%d] len = %d, want <= %d", i, len(p), embeddingBodyChunkSize)
		}
		if !utf8.ValidString(p) {
			t.Errorf("piece[%d] splits a UTF-8 character: %q", i, p)
		}
	}
}

func embedAccount(id, baseURL, wire, key string) protocol.Account {
	return protocol.Account{
		ID:         id,
		Settings:   json.RawMessage(`{"base_url":"` + baseURL + `","wire_api":"` + wire + `"}`),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key},
	}
}

func embedCall(acct protocol.Account, model, format, body string) sdk.Call {
	return sdk.Call{
		Account: acct,
		Request: llm.Request{Model: model, Native: &llm.Native{Format: format, Body: json.RawMessage(body)}},
	}
}

func TestGeminiEmbeddingsOpenAIWire(t *testing.T) {
	t.Run("embedContent translates to /embeddings and back", func(t *testing.T) {
		srv, recorded := newCompactUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.25,0.5,0.75]}],"model":"text-embedding-3-small","usage":{"prompt_tokens":4,"total_tokens":4}}`)
		})
		acct := embedAccount("compat", srv.URL+"/v1", "chat", "sk-test")
		call := embedCall(acct, "text-embedding-3-small", llm.FormatGeminiEmbedContent,
			`{"content":{"parts":[{"text":"hello"}]},"outputDimensionality":3}`)
		rec := &embedBodyRec{}
		if err := geminiEmbeddingsTo(context.Background(), call, rec, llm.FormatGeminiEmbedContent); err != nil {
			t.Fatalf("geminiEmbeddingsTo: %v", err)
		}
		reqs := recorded()
		if len(reqs) != 1 || reqs[0].path != "/v1/embeddings" {
			t.Fatalf("upstream requests = %+v", reqs)
		}
		var sent map[string]any
		if err := json.Unmarshal(reqs[0].body, &sent); err != nil {
			t.Fatal(err)
		}
		if sent["model"] != "text-embedding-3-small" || sent["input"] != "hello" || sent["dimensions"] != float64(3) {
			t.Errorf("upstream body = %+v", sent)
		}
		var reply struct {
			Embedding struct {
				Values []float64 `json:"values"`
			} `json:"embedding"`
			UsageMetadata struct {
				PromptTokenCount int64 `json:"promptTokenCount"`
			} `json:"usageMetadata"`
		}
		if err := json.Unmarshal([]byte(rec.body()), &reply); err != nil {
			t.Fatalf("reply %s: %v", rec.body(), err)
		}
		if !reflect.DeepEqual(reply.Embedding.Values, []float64{0.25, 0.5, 0.75}) || reply.UsageMetadata.PromptTokenCount != 4 {
			t.Fatalf("reply = %+v", reply)
		}
		if rec.usage == nil || rec.usage.InputTokens == nil || *rec.usage.InputTokens != 4 {
			t.Errorf("usage = %+v, want 4", rec.usage)
		}
	})

	t.Run("batchEmbedContents preserves order by index and splits on dimensions", func(t *testing.T) {
		callCount := 0
		srv, recorded := newCompactUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
			callCount++
			w.Header().Set("Content-Type", "application/json")
			if callCount == 1 {
				io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":1,"embedding":[3.0,4.0]},{"object":"embedding","index":0,"embedding":[1.0,2.0]}],"usage":{"prompt_tokens":5}}`)
			} else {
				io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[5.0,6.0,7.0]}],"usage":{"prompt_tokens":2}}`)
			}
		})
		acct := embedAccount("compat", srv.URL+"/v1", "responses", "sk-test")
		call := embedCall(acct, "text-embedding-3-small", llm.FormatGeminiBatchEmbedContents,
			`{"requests":[`+
				`{"content":{"parts":[{"text":"a"}]},"outputDimensionality":2},`+
				`{"content":{"parts":[{"text":"b"}]},"outputDimensionality":2},`+
				`{"content":{"parts":[{"text":"c"}]},"outputDimensionality":3}]}`)
		rec := &embedBodyRec{}
		if err := geminiEmbeddingsTo(context.Background(), call, rec, llm.FormatGeminiBatchEmbedContents); err != nil {
			t.Fatalf("geminiEmbeddingsTo: %v", err)
		}
		if len(recorded()) != 2 {
			t.Fatalf("upstream calls = %d, want 2", len(recorded()))
		}
		var reply struct {
			Embeddings []struct {
				Values []float64 `json:"values"`
			} `json:"embeddings"`
			UsageMetadata struct {
				PromptTokenCount int64 `json:"promptTokenCount"`
			} `json:"usageMetadata"`
		}
		if err := json.Unmarshal([]byte(rec.body()), &reply); err != nil {
			t.Fatalf("reply %s: %v", rec.body(), err)
		}
		if len(reply.Embeddings) != 3 ||
			!reflect.DeepEqual(reply.Embeddings[0].Values, []float64{1, 2}) ||
			!reflect.DeepEqual(reply.Embeddings[1].Values, []float64{3, 4}) ||
			!reflect.DeepEqual(reply.Embeddings[2].Values, []float64{5, 6, 7}) ||
			reply.UsageMetadata.PromptTokenCount != 7 {
			t.Fatalf("reply = %+v", reply)
		}
	})

	t.Run("gemini wire passes through unchanged", func(t *testing.T) {
		const reqBody = `{"content":{"parts":[{"text":"hi"}]}}`
		const respBody = `{"embedding":{"values":[0.5]},"usageMetadata":{"promptTokenCount":2},"label":"中文🌍"}`
		prev := embeddingBodyChunkSize
		embeddingBodyChunkSize = strings.Index(respBody, "🌍") + 2
		t.Cleanup(func() { embeddingBodyChunkSize = prev })
		srv, recorded := newCompactUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, respBody)
		})
		acct := embedAccount("compat-gemini", srv.URL+"/v1beta", "gemini", "goog-key")
		call := embedCall(acct, "gemini-embedding-001", llm.FormatGeminiEmbedContent, reqBody)
		rec := &embedBodyRec{}
		if err := geminiEmbeddingsTo(context.Background(), call, rec, llm.FormatGeminiEmbedContent); err != nil {
			t.Fatalf("geminiEmbeddingsTo: %v", err)
		}
		reqs := recorded()
		if len(reqs) != 1 || reqs[0].path != "/v1beta/models/gemini-embedding-001:embedContent" || string(reqs[0].body) != reqBody {
			t.Fatalf("upstream = %+v", reqs)
		}
		rec.checkChunks(t)
		if rec.body() != respBody {
			t.Errorf("reply = %s, want %s", rec.body(), respBody)
		}
	})

	t.Run("gemini wire rewrites aliased model in single and batch bodies", func(t *testing.T) {
		const respSingle = `{"embedding":{"values":[0.5]}}`
		const respBatch = `{"embeddings":[{"values":[0.1]},{"values":[0.2]}]}`
		srv, recorded := newCompactUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, ":batchEmbedContents") {
				io.WriteString(w, respBatch)
				return
			}
			io.WriteString(w, respSingle)
		})
		acct := embedAccount("compat-gemini", srv.URL+"/v1beta", "gemini", "goog-key")

		singleCall := embedCall(acct, "gemini-embedding-001", llm.FormatGeminiEmbedContent,
			`{"model":"models/client-alias","content":{"parts":[{"text":"hi"}]}}`)
		if err := geminiEmbeddingsTo(context.Background(), singleCall, &embedBodyRec{}, llm.FormatGeminiEmbedContent); err != nil {
			t.Fatalf("single: %v", err)
		}

		batchCall := embedCall(acct, "gemini-embedding-001", llm.FormatGeminiBatchEmbedContents,
			`{"requests":[{"model":"models/client-alias","content":{"parts":[{"text":"a"}]}},{"model":"models/client-alias","content":{"parts":[{"text":"b"}]}}]}`)
		if err := geminiEmbeddingsTo(context.Background(), batchCall, &embedBodyRec{}, llm.FormatGeminiBatchEmbedContents); err != nil {
			t.Fatalf("batch: %v", err)
		}

		const unchangedBatch = `{"requests": [{"model": "models/gemini-embedding-001", "content": {"parts": [{"text": "a"}]}}, {"model": "models/gemini-embedding-001", "content": {"parts": [{"text": "b"}]}}]}`
		sameCall := embedCall(acct, "gemini-embedding-001", llm.FormatGeminiBatchEmbedContents, unchangedBatch)
		if err := geminiEmbeddingsTo(context.Background(), sameCall, &embedBodyRec{}, llm.FormatGeminiBatchEmbedContents); err != nil {
			t.Fatalf("unchanged batch: %v", err)
		}

		reqs := recorded()
		if len(reqs) != 3 {
			t.Fatalf("got %d upstream requests, want 3", len(reqs))
		}
		var singleSent struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal(reqs[0].body, &singleSent); err != nil || singleSent.Model != "models/gemini-embedding-001" {
			t.Errorf("single body = %s, want model models/gemini-embedding-001", reqs[0].body)
		}
		var batchSent struct {
			Requests []struct {
				Model string `json:"model"`
			} `json:"requests"`
		}
		if err := json.Unmarshal(reqs[1].body, &batchSent); err != nil || len(batchSent.Requests) != 2 ||
			batchSent.Requests[0].Model != "models/gemini-embedding-001" || batchSent.Requests[1].Model != "models/gemini-embedding-001" {
			t.Errorf("batch body = %s, want rewritten inner models", reqs[1].body)
		}
		if string(reqs[2].body) != unchangedBatch {
			t.Errorf("unchanged batch body = %s, want byte-identical %s", reqs[2].body, unchangedBatch)
		}
	})

	t.Run("messages wire returns retryable credential-scoped unsupported", func(t *testing.T) {
		srv, recorded := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		acct := embedAccount("compat-messages", srv.URL+"/v1", "messages", "sk-test")
		call := embedCall(acct, "text-embedding-3-small", llm.FormatGeminiEmbedContent,
			`{"content":{"parts":[{"text":"hi"}]}}`)
		err := geminiEmbeddingsTo(context.Background(), call, &embedBodyRec{}, llm.FormatGeminiEmbedContent)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable {
			t.Fatalf("err = %+v, want retryable CodeUnsupported ScopeCredential", err)
		}
		if len(recorded()) != 0 {
			t.Errorf("upstream got %d requests, want 0", len(recorded()))
		}
	})
}

func TestGeminiEmbeddingsOpenAIRefusalsAndScope(t *testing.T) {
	unsupportedCases := []struct {
		name      string
		format    string
		body      string
		wantField string
	}{
		{"non-text part", llm.FormatGeminiEmbedContent, `{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"AA"}}]}}`, "inlineData"},
		{"taskType", llm.FormatGeminiEmbedContent, `{"content":{"parts":[{"text":"hi"}]},"taskType":"RETRIEVAL_QUERY"}`, "taskType"},
		{"title", llm.FormatGeminiEmbedContent, `{"content":{"parts":[{"text":"hi"}]},"title":"Doc"}`, "title"},
	}
	for _, tc := range unsupportedCases {
		t.Run("unsupported/"+tc.name, func(t *testing.T) {
			srv, recorded := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				w.WriteHeader(http.StatusInternalServerError)
			})
			acct := embedAccount("compat", srv.URL+"/v1", "chat", "sk-test")
			call := embedCall(acct, "text-embedding-3-small", tc.format, tc.body)
			err := geminiEmbeddingsTo(context.Background(), call, &embedBodyRec{}, tc.format)
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable {
				t.Fatalf("err = %+v, want retryable CodeUnsupported ScopeCredential", err)
			}
			if !strings.Contains(strings.ToLower(e.Message), strings.ToLower(tc.wantField)) {
				t.Errorf("message = %q, want it to name %q", e.Message, tc.wantField)
			}
			if len(recorded()) != 0 {
				t.Errorf("upstream got %d requests, want 0", len(recorded()))
			}
		})
	}

	cases := []struct {
		name      string
		format    string
		body      string
		suffix    string
		wantField string
	}{
		{"bad dimensions", llm.FormatGeminiEmbedContent, `{"content":{"parts":[{"text":"hi"}]},"outputDimensionality":0}`, "", "outputDimensionality"},
		{"empty requests", llm.FormatGeminiBatchEmbedContents, `{"requests":[]}`, "", "requests"},
		{"streaming", llm.FormatGeminiEmbedContent, `{"content":{"parts":[{"text":"hi"}]},"stream":true}`, "", "stream"},
		{"thinking suffix", llm.FormatGeminiEmbedContent, `{"content":{"parts":[{"text":"hi"}]}}`, "high", "thinking suffix"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, recorded := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				w.WriteHeader(http.StatusInternalServerError)
			})
			acct := embedAccount("compat", srv.URL+"/v1", "chat", "sk-test")
			call := embedCall(acct, "text-embedding-3-small", tc.format, tc.body)
			call.Request.Options.ThinkingSuffix = tc.suffix
			err := geminiEmbeddingsTo(context.Background(), call, &embedBodyRec{}, tc.format)
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeInvalidRequest || e.Status != http.StatusBadRequest || e.Scope != llm.ScopeRequest {
				t.Fatalf("err = %+v, want 400 CodeInvalidRequest ScopeRequest", err)
			}
			if !strings.Contains(strings.ToLower(e.Message), strings.ToLower(tc.wantField)) {
				t.Errorf("message = %q, want it to name %q", e.Message, tc.wantField)
			}
			if len(recorded()) != 0 {
				t.Errorf("upstream got %d requests, want 0", len(recorded()))
			}
		})
	}

	t.Run("bad upstream reply is ScopeRequest", func(t *testing.T) {
		srv, _ := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"list","data":[{"index":9,"embedding":[1.0]}]}`)
		})
		acct := embedAccount("compat", srv.URL+"/v1", "chat", "sk-test")
		call := embedCall(acct, "text-embedding-3-small", llm.FormatGeminiEmbedContent,
			`{"content":{"parts":[{"text":"hi"}]}}`)
		err := geminiEmbeddingsTo(context.Background(), call, &embedBodyRec{}, llm.FormatGeminiEmbedContent)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest {
			t.Fatalf("err = %+v, want CodeUpstream ScopeRequest", err)
		}
	})

	t.Run("reply is chunked into bounded pieces", func(t *testing.T) {
		prev := embeddingBodyChunkSize
		embeddingBodyChunkSize = 24
		t.Cleanup(func() { embeddingBodyChunkSize = prev })

		srv, _ := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"list","data":[{"index":0,"embedding":[0.125,0.25,0.5,1.0,1.5,2.5]}],"usage":{"prompt_tokens":3}}`)
		})
		acct := embedAccount("compat", srv.URL+"/v1", "chat", "sk-test")
		call := embedCall(acct, "text-embedding-3-small", llm.FormatGeminiEmbedContent,
			`{"content":{"parts":[{"text":"hi"}]}}`)
		rec := &embedBodyRec{}
		if err := geminiEmbeddingsTo(context.Background(), call, rec, llm.FormatGeminiEmbedContent); err != nil {
			t.Fatalf("geminiEmbeddingsTo: %v", err)
		}
		rec.checkChunks(t)
	})
}
