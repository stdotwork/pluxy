package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

func endpointHandler(t *testing.T, reply func(account string, req llm.Request) []llm.Event) (http.Handler, *[]string, *[]llm.Request) {
	t.Helper()
	return endpointHandlerOver(t, []route.Account{{ID: "a"}, {ID: "b"}}, reply)
}

func endpointHandlerOver(t *testing.T, accounts []route.Account, reply func(account string, req llm.Request) []llm.Event) (http.Handler, *[]string, *[]llm.Request) {
	t.Helper()
	return endpointHandlerWith(t, &Config{ClientKeys: []string{"k"}}, accounts, reply)
}

func endpointHandlerWith(t *testing.T, cfg *Config, accounts []route.Account, reply func(account string, req llm.Request) []llm.Event) (http.Handler, *[]string, *[]llm.Request) {
	t.Helper()
	var tried []string
	var seen []llm.Request
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("an endpoint request went to generate")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	ep := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		tried = append(tried, a.ID)
		seen = append(seen, req)
		return &events{evs: reply(a.ID, req)}
	}
	router, err := route.New(route.Config{}, accounts, gen, nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(fixedSource{&Generation{Config: cfg, Router: router, Attempt: gen, Endpoint: ep}}, nil), &tried, &seen
}

func postEndpoint(h http.Handler, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer k")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	h.ServeHTTP(w, r)
	return w
}

func bodyReply(contentType string, pieces ...string) []llm.Event {
	raw, _ := json.Marshal(llm.EndpointReply{ContentType: contentType})
	evs := []llm.Event{{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: llm.FormatOpenAIResponsesCompact, Raw: raw}}}
	for _, p := range pieces {
		b, _ := json.Marshal(p)
		evs = append(evs, llm.Event{Type: llm.EventNative, Raw: b})
	}
	return append(evs, llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
}

func endpointStreamHandler(t *testing.T, reply func(req llm.Request) route.Stream) http.Handler {
	t.Helper()
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("an endpoint request went to generate")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	ep := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream { return reply(req) }
	router, err := route.New(route.Config{}, []route.Account{{ID: "a"}}, gen, nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Endpoint: ep, Info: servesGemini}}, nil)
}

func servesGemini(string) protocol.Info {
	return protocol.Info{PayloadChannel: geminiChannel}
}

type endpointPause struct {
	entered chan struct{}
	release chan struct{}
}

func pausedEndpointReply(format, contentType string, pieces []string, pauses map[int]endpointPause) route.Stream {
	raw, _ := json.Marshal(llm.EndpointReply{ContentType: contentType})
	steps := []func() llm.Event{
		func() llm.Event {
			return llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: format, Raw: raw}}
		},
	}
	for i, piece := range pieces {
		i, piece := i, piece
		steps = append(steps, func() llm.Event {
			if pause, ok := pauses[i]; ok {
				close(pause.entered)
				<-pause.release
			}
			body, _ := json.Marshal(piece)
			return llm.Event{Type: llm.EventNative, Raw: body}
		})
	}
	steps = append(steps, func() llm.Event {
		return llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
	})
	return &stepStream{steps: steps}
}

type stepStream struct {
	steps []func() llm.Event
	i     int
}

func (s *stepStream) Next() llm.Event {
	f := s.steps[s.i]
	if s.i < len(s.steps)-1 {
		s.i++
	}
	return f()
}

func (*stepStream) Close() {}

type responseWriter struct {
	mu      sync.Mutex
	header  http.Header
	status  int
	body    strings.Builder
	flushed bool
}

func newResponseWriter() *responseWriter { return &responseWriter{header: make(http.Header)} }

func (w *responseWriter) Header() http.Header { return w.header }

func (w *responseWriter) WriteHeader(status int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == 0 {
		w.status = status
	}
}

func (w *responseWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(p)
}

func (w *responseWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushed = true
	return nil
}

func (w *responseWriter) Flush() { _ = w.FlushError() }

func (w *responseWriter) snapshot() (int, string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status, w.body.String(), w.flushed
}

func waitForBody(t *testing.T, w *responseWriter, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		_, body, _ := w.snapshot()
		if strings.Contains(body, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("body did not contain %q within %s: %q", want, timeout, body)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func serveEndpointAsync(h http.Handler, w http.ResponseWriter, path, body string) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer k")
		h.ServeHTTP(w, r)
	}()
	return done
}

func TestEndpointCompactPassesBodyThrough(t *testing.T) {
	h, _, seen := endpointHandler(t, func(string, llm.Request) []llm.Event {
		return bodyReply("application/json", `{"object":"response.compaction",`, `"output":[]}`)
	})
	for _, path := range []string{"/v1/responses/compact", "/backend-api/codex/responses/compact"} {
		*seen = nil
		w := postEndpoint(h, path, `{"model":"gpt-x(high)","input":"hi"}`, map[string]string{"Session-Id": "s1", "User-Agent": "codex_cli_rs/0.154.0"})
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || w.Body.String() != `{"object":"response.compaction","output":[]}` {
			t.Fatalf("%s: got %d %q %s", path, w.Code, w.Header().Get("Content-Type"), w.Body)
		}
		req := (*seen)[0]
		if req.Model != "gpt-x" || req.Options.ThinkingSuffix != "high" || req.Native == nil || req.Native.Format != llm.FormatOpenAIResponsesCompact {
			t.Fatalf("%s: request = %+v", path, req)
		}
		if req.Native.Headers["session-id"] != "s1" || req.Native.Headers["user-agent"] != "codex_cli_rs/0.154.0" || !strings.Contains(string(req.Native.Body), `"model":"gpt-x"`) {
			t.Fatalf("%s: native = %+v %s", path, req.Native.Headers, req.Native.Body)
		}
	}
}

func TestEndpointsReplayItemsPluxyMade(t *testing.T) {
	h, _, seen := endpointHandler(t, func(string, llm.Request) []llm.Event {
		return bodyReply("application/json", `{"object":"response.compaction","output":[]}`)
	})
	body := `{"model":"gpt-x","input":[` +
		`{"type":"message","role":"user","content":"Draw a cat"},` +
		`{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","result":"iVBORw0KGgo="},` +
		`{"type":"web_search_call","id":"ws_pluxy_0123456789abcdef01234567","status":"completed","action":{"type":"search","query":"cats"}},` +
		`{"type":"web_search_call","id":"ws_68a1","status":"completed","action":{"type":"search","query":"dogs"}}]}`
	for _, path := range []string{"/v1/responses/compact", "/v1/responses/input_tokens"} {
		*seen = nil
		postEndpoint(h, path, body, nil)
		if len(*seen) != 1 {
			t.Fatalf("%s: %d calls reached the extension, want 1", path, len(*seen))
		}
		got := string((*seen)[0].Native.Body)
		if strings.Contains(got, "_pluxy_") || !strings.Contains(got, `"id":"ws_68a1"`) || !strings.Contains(got, `"content":"Draw a cat"`) ||
			!strings.Contains(got, `{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo=","detail":"auto"}]}`) {
			t.Errorf("%s: the extension got %s, want pluxy's image as an input image, no pluxy items, and the rest", path, got)
		}
	}
}

func TestEndpointCompactRefusals(t *testing.T) {
	h, accounts, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
		return bodyReply("application/json", `{}`)
	})
	for body, want := range map[string]string{
		`{"model":"m","stream":true}`: "Streaming not supported for compact responses",
		`[1]`:                         "not a JSON object",
	} {
		w := postEndpoint(h, "/v1/responses/compact", body, nil)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: got %d %s", body, w.Code, w.Body)
		}
	}
	if len(*accounts) != 0 {
		t.Fatalf("attempts went to %v", *accounts)
	}
}

func TestEndpointErrorsRoute(t *testing.T) {
	n := 0
	h, accounts, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
		n++
		if n == 1 {
			return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "no"}}}
		}
		return bodyReply("application/json", `{"ok":true}`)
	})
	w := postEndpoint(h, "/v1/responses/compact", `{"model":"m"}`, nil)
	if w.Code != http.StatusOK || w.Body.String() != `{"ok":true}` || len(*accounts) != 2 || (*accounts)[0] == (*accounts)[1] {
		t.Fatalf("got %d %s after %v", w.Code, w.Body, *accounts)
	}

	h, _, _ = endpointHandler(t, func(string, llm.Request) []llm.Event {
		return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Status: 429, Scope: llm.ScopeCredential, Retryable: true, Message: "slow down", RetryAfterMS: 2000}}}
	})
	w = postEndpoint(h, "/v1/responses/compact", `{"model":"m"}`, nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" || !strings.Contains(w.Body.String(), `"rate_limit_error"`) {
		t.Fatalf("got %d %v %s", w.Code, w.Header(), w.Body)
	}
}

func TestEndpointStreamAndBreaches(t *testing.T) {
	for _, ct := range []string{"text/event-stream", wirecasetest.Mix("text/event-stream")} {
		h, _, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
			evs := bodyReply(ct, "data: 1\n\n")
			evs[len(evs)-1] = llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "broke"}}
			return evs
		})
		w := postEndpoint(h, "/v1/responses/compact", `{"model":"m"}`, nil)
		if w.Header().Get("Content-Type") != ct || w.Header().Get("Cache-Control") != "no-cache" || !strings.HasPrefix(w.Body.String(), "data: 1\n\nevent: error\ndata: {") || !strings.Contains(w.Body.String(), "broke") {
			t.Fatalf("%s: got %v %q", ct, w.Header(), w.Body)
		}
	}

	h, _, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
		evs := bodyReply("application/json", `{"a":`)
		return append(evs[:2], llm.Event{Type: llm.EventItemStart, Item: &llm.ItemStart{Kind: llm.ItemMessage}})
	})
	w := postEndpoint(h, "/v1/responses/compact", `{"model":"m"}`, nil)
	if w.Body.String() != `{"a":` {
		t.Fatalf("got %q", w.Body)
	}

	h, _, _ = endpointHandler(t, func(string, llm.Request) []llm.Event {
		return []llm.Event{{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{}}, {Type: llm.EventFinish, Finish: &llm.Finish{}}}
	})
	w = postEndpoint(h, "/v1/responses/compact", `{"model":"m"}`, nil)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "content type") {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}

	h, _, _ = endpointHandler(t, func(string, llm.Request) []llm.Event {
		evs := bodyReply("application/json", `{}`)
		evs[0].Response.Format = llm.FormatOpenAIResponses
		return evs
	})
	w = postEndpoint(h, "/v1/responses/compact", `{"model":"m"}`, nil)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "openai.responses reply") {
		t.Fatalf("a reply in another format: got %d %s", w.Code, w.Body)
	}
}

func TestEndpointKeepAlive(t *testing.T) {
	shortKeepAlive(t, 80*time.Millisecond)
	release := func(once *sync.Once, ch chan struct{}) { once.Do(func() { close(ch) }) }

	t.Run("SSE", func(t *testing.T) {
		afterFirst := endpointPause{entered: make(chan struct{}), release: make(chan struct{})}
		insideSecond := endpointPause{entered: make(chan struct{}), release: make(chan struct{})}
		var once1, once2 sync.Once
		t.Cleanup(func() {
			release(&once1, afterFirst.release)
			release(&once2, insideSecond.release)
		})
		h := endpointStreamHandler(t, func(llm.Request) route.Stream {
			return pausedEndpointReply(llm.FormatOpenAIResponsesCompact, "text/event-stream",
				[]string{"data: one\n\n", "data: two\n", "\n"}, map[int]endpointPause{1: afterFirst, 2: insideSecond})
		})
		w := newResponseWriter()
		done := serveEndpointAsync(h, w, "/v1/responses/compact", `{"model":"m"}`)
		waitForBody(t, w, "data: one\n\n", time.Second)
		waitForBody(t, w, keepAliveComment, time.Second)
		_, before, flushed := w.snapshot()
		if !flushed {
			t.Error("the comment was not flushed")
		}
		commentCount := strings.Count(before, keepAliveComment)
		release(&once1, afterFirst.release)
		waitForBody(t, w, "data: two\n", time.Second)
		time.Sleep(2 * keepAliveAfter)
		_, during, _ := w.snapshot()
		if got := strings.Count(during, keepAliveComment); got != commentCount {
			t.Fatalf("a comment went inside an event: %q", during)
		}
		release(&once2, insideSecond.release)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("the endpoint reply did not finish")
		}
		status, body, _ := w.snapshot()
		if status != http.StatusOK || strings.Count(body, keepAliveComment) != commentCount {
			t.Fatalf("got %d %q; want status 200 with the comments only between events", status, body)
		}
		if !strings.Contains(body, "data: one\n\n"+keepAliveComment+"data: two\n\n") {
			t.Fatalf("the comment is not between whole events: %q", body)
		}
	})

	t.Run("JSON", func(t *testing.T) {
		between := endpointPause{entered: make(chan struct{}), release: make(chan struct{})}
		var once sync.Once
		t.Cleanup(func() { release(&once, between.release) })
		h := endpointStreamHandler(t, func(llm.Request) route.Stream {
			return pausedEndpointReply(llm.FormatOpenAIResponsesCompact, "application/json",
				[]string{`{"one":1,`, `"two":2}`}, map[int]endpointPause{1: between})
		})
		w := newResponseWriter()
		done := serveEndpointAsync(h, w, "/v1/responses/compact", `{"model":"m"}`)
		waitForBody(t, w, `{"one":1,`, time.Second)
		time.Sleep(2 * keepAliveAfter)
		release(&once, between.release)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("the endpoint reply did not finish")
		}
		status, body, _ := w.snapshot()
		if status != http.StatusOK || body != `{"one":1,"two":2}` || strings.Contains(body, keepAliveComment) {
			t.Fatalf("got %d %q; want the JSON body without a keep-alive", status, body)
		}
	})

	t.Run("Gemini Interactions", func(t *testing.T) {
		between := endpointPause{entered: make(chan struct{}), release: make(chan struct{})}
		var once sync.Once
		t.Cleanup(func() { release(&once, between.release) })
		h := endpointStreamHandler(t, func(llm.Request) route.Stream {
			return pausedEndpointReply(llm.FormatGeminiInteractions, "text/event-stream",
				[]string{"event: interaction.start\ndata: {}\n\n", "event: interaction.complete\ndata: {}\n\n"}, map[int]endpointPause{1: between})
		})
		w := newResponseWriter()
		done := serveEndpointAsync(h, w, "/v1beta/interactions", `{"model":"models/m","stream":true}`)
		waitForBody(t, w, "event: interaction.start", time.Second)
		time.Sleep(2 * keepAliveAfter)
		release(&once, between.release)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("the Interactions reply did not finish")
		}
		status, body, _ := w.snapshot()
		if status != http.StatusOK || !strings.Contains(body, "event: interaction.complete") {
			t.Fatalf("got %d %q; want both Interactions events", status, body)
		}
		if strings.Contains(body, keepAliveComment) {
			t.Fatalf("a keep-alive comment on the Gemini Interactions route: %q", body)
		}
	})
}

func TestEndpointAlphaSearch(t *testing.T) {
	h, accounts, seen := endpointHandlerOver(t, []route.Account{{ID: "a", Models: []route.ModelEntry{{Name: "gpt-x"}}}},
		func(string, llm.Request) []llm.Event {
			evs := bodyReply("application/json", `{"results":[]}`)
			evs[0].Response.Format = llm.FormatCodexAlphaSearch
			return evs
		})
	headers := map[string]string{"Version": "0.154.0", "User-Agent": "codex_cli_rs/0.154.0", "Session_id": "s1", "X-Client-Request-Id": "r1", "Session-Id": "ignored"}
	for _, path := range []string{"/v1/alpha/search", "/backend-api/codex/alpha/search"} {
		for _, body := range []string{`{"query":"q"}`, `{"model":"gpt-x","query":"q"}`} {
			*seen, *accounts = nil, nil
			w := postEndpoint(h, path, body, headers)
			if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || w.Body.String() != `{"results":[]}` {
				t.Fatalf("%s %s: got %d %q %s", path, body, w.Code, w.Header().Get("Content-Type"), w.Body)
			}
			req := (*seen)[0]
			if req.Native == nil || req.Native.Format != llm.FormatCodexAlphaSearch || string(req.Native.Body) != body {
				t.Fatalf("%s %s: native = %+v", path, body, req.Native)
			}
			if want := map[string]string{"version": "0.154.0", "user-agent": "codex_cli_rs/0.154.0", "session_id": "s1", "x-client-request-id": "r1"}; !reflect.DeepEqual(req.Native.Headers, want) {
				t.Fatalf("%s %s: headers = %v, want %v", path, body, req.Native.Headers, want)
			}
		}
	}
	*seen, *accounts = nil, nil
	if w := postEndpoint(h, "/v1/alpha/search", `{"model":"other"}`, nil); w.Code != http.StatusNotFound || len(*accounts) != 0 {
		t.Fatalf("unknown model: got %d %s after %v", w.Code, w.Body, *accounts)
	}
	if w := postEndpoint(h, "/v1/responses/compact", `{"input":"hi"}`, nil); w.Code != http.StatusNotFound || len(*accounts) != 0 {
		t.Fatalf("compact without a model: got %d %s after %v", w.Code, w.Body, *accounts)
	}
}

func TestEndpointInputTokensEstimatesWhenNoAccountCanCount(t *testing.T) {
	const body = `{"model":"gpt-test","instructions":"Be brief.","input":[{"role":"user","content":[{"type":"input_text","text":"Say hello"}]}],"tools":[{"type":"function","name":"get_weather","description":"Weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}]}`
	h, accounts, seen := endpointHandlerOver(t, []route.Account{{ID: "chat", Models: []route.ModelEntry{{Name: "gpt-test"}}}},
		func(string, llm.Request) []llm.Event {
			return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "no count endpoint"}}}
		})
	w := postEndpoint(h, "/v1/responses/input_tokens", body, map[string]string{"User-Agent": "codex_cli_rs/0.154.0"})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || w.Body.String() != `{"input_tokens":27,"object":"response.input_tokens"}` {
		t.Fatalf("got %d %q %s, want 200 with the core estimate", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	if len(*accounts) != 1 || (*accounts)[0] != "chat" {
		t.Fatalf("attempts went to %v, want chat", *accounts)
	}
	req := (*seen)[0]
	if req.Native == nil || req.Native.Format != llm.FormatOpenAIResponsesInputTokens || string(req.Native.Body) != body || req.Native.Headers["user-agent"] != "codex_cli_rs/0.154.0" {
		t.Fatalf("endpoint request = %+v, want the client's Responses body and header", req.Native)
	}
}

func TestEndpointFinishUsageIsRecordedAndPriced(t *testing.T) {
	for _, c := range []struct {
		path, format, body string
	}{
		{"/v1/embeddings", llm.FormatOpenAIEmbeddings, `{"model":"m","input":"hi"}`},
		{"/v1/images/generations", llm.FormatOpenAIImagesGenerations, `{"model":"m","prompt":"a cat"}`},
	} {
		t.Run(c.path, func(t *testing.T) {
			gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
				return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
			}
			ep := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
				evs := bodyReply("application/json", `{"usage":{"input_tokens":1000000,"output_tokens":500000}}`)
				evs[0].Response.Format = c.format
				evs[len(evs)-1].Usage = &llm.Usage{InputTokens: i64(1_000_000), OutputTokens: i64(500_000)}
				return &events{evs: evs}
			}
			router, err := route.New(route.Config{}, []route.Account{{ID: "a", Extension: "ext"}}, gen, nil)
			if err != nil {
				t.Fatal(err)
			}
			store, err := usage.Open(usage.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			g := &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Endpoint: ep, Usage: store,
				Price: fixedPrice(usage.Price{Rates: usage.Rates{Input: 2, Output: 10}})}
			w := postEndpoint(NewHandler(fixedSource{g}, nil), c.path, c.body, nil)
			if w.Code != 200 {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			e := onlyEvent(t, store)
			if e.Tokens.Input == nil || *e.Tokens.Input != 1_000_000 || e.Tokens.Output == nil || *e.Tokens.Output != 500_000 {
				t.Errorf("tokens %+v, want 1000000 in and 500000 out", e.Tokens)
			}
			if e.CostUSD == nil || *e.CostUSD != 7 || e.CostMissing != "" {
				t.Errorf("cost %v missing %q, want 7 priced", e.CostUSD, e.CostMissing)
			}
		})
	}
}

func TestEndpointReplyLossesAreLogged(t *testing.T) {
	out := captureLog(t)
	h, _, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
		evs := bodyReply("application/json", `{"data":[]}`)
		evs[0].Response.Format = llm.FormatOpenAIImagesGenerations
		evs[0].Response.Translation = &llm.Translation{To: llm.FormatGeminiGenerate,
			Losses: []llm.Loss{{Kind: llm.LossDropped, Path: "quality", Detail: "Gemini cannot apply \"high\""}}}
		return evs
	})
	w := postEndpoint(h, "/v1/images/generations", `{"model":"m","prompt":"a cat","quality":"high"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if line := out.String(); !strings.Contains(line, "translation: request dropped quality (Gemini cannot apply") {
		t.Errorf("log = %q, want the dropped quality named in a translation line", line)
	}
}

func TestEndpointRequestCarriesDropPolicy(t *testing.T) {
	for _, policy := range []string{"", llm.DropReport, llm.DropReject} {
		cfg := &Config{ClientKeys: []string{"k"}, DropPolicy: policy}
		h, _, seen := endpointHandlerWith(t, cfg, []route.Account{{ID: "a"}}, func(string, llm.Request) []llm.Event {
			return bodyReply("application/json", `{}`)
		})
		postEndpoint(h, "/v1/responses/compact", `{"model":"m","input":"hi"}`, nil)
		if len(*seen) != 1 || (*seen)[0].DropPolicy != policy {
			t.Errorf("drop_policy %q: the endpoint request carried %+v", policy, *seen)
		}
	}
}
