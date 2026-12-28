package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func createOnceHandler(t *testing.T, u *videoUpstream) http.Handler {
	return createOnceHandlerWith(t, u, u.endpoint)
}

func createOnceHandlerWith(t *testing.T, u *videoUpstream, endpoint route.AttemptFunc) http.Handler {
	t.Helper()
	g := videoGeneration(t, u, route.NewState(), videoAccount("a", protocol.CredentialAPIKey), videoAccount("b", protocol.CredentialAPIKey))
	g.Config.ClientKeys = []string{"k", "k2"}
	g.Endpoint = endpoint
	src := &swapSource{}
	src.g.Store(g)
	return NewHandler(src, nil)
}

func postWithKey(h http.Handler, ctx context.Context, path, body, clientKey string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+clientKey)
	r.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	h.ServeHTTP(w, r)
	return w
}

func creates(u *videoUpstream) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.n
}

func TestVideoCreateRetryWithOneKeyMakesOneJob(t *testing.T) {
	for _, tc := range []struct{ path, header string }{
		{"/v1/videos/generations", "X-Idempotency-Key"},
		{"/v1/videos/edits", "Idempotency-Key"},
		{"/v1/videos", "Idempotency-Key"},
		{"/v1/videos", "X-Idempotency-Key"},
	} {
		u := newVideoUpstream(map[string]string{"a": "team-a", "b": "team-b"})
		h := createOnceHandler(t, u)
		body := `{"model":"grok-imagine-video","prompt":"a lake","video":{"url":"https://example.com/v.mp4"}}`
		key := map[string]string{tc.header: "retry-1"}
		first := postWithKey(h, context.Background(), tc.path, body, "k", key)
		again := postWithKey(h, context.Background(), tc.path, body, "k", key)
		if first.Code != http.StatusOK || again.Code != http.StatusOK || again.Body.String() != first.Body.String() {
			t.Fatalf("%s %s: first %d %s, again %d %s", tc.path, tc.header, first.Code, first.Body, again.Code, again.Body)
		}
		if creates(u) != 1 || again.Header().Get(replayedHeader) != "true" || again.Header().Get(PinHeader) != first.Header().Get(PinHeader) {
			t.Fatalf("%s %s: %d upstream creates, replay headers %v", tc.path, tc.header, creates(u), again.Header())
		}
		other := postWithKey(h, context.Background(), tc.path, body, "k", map[string]string{tc.header: "retry-2"})
		otherClient := postWithKey(h, context.Background(), tc.path, body, "k2", key)
		none := postWithKey(h, context.Background(), tc.path, body, "k", nil)
		if other.Code != http.StatusOK || otherClient.Code != http.StatusOK || none.Code != http.StatusOK || creates(u) != 4 {
			t.Fatalf("%s %s: another key, another client key and no key made %d creates in all, want 4", tc.path, tc.header, creates(u))
		}
	}
}

func TestVideoCreateRetryWhileTheFirstRunsWaitsForIt(t *testing.T) {
	t.Parallel()
	u := newVideoUpstream(map[string]string{"a": "team-a"})
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	u.create = func(string) *llm.Error {
		started <- struct{}{}
		<-release
		return nil
	}
	h := createOnceHandlerWith(t, u, func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		s := u.endpoint(ctx, ext, a, req)
		if ctx.Err() != nil {
			s.Close()
			return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeCancelled, Message: "cancelled"}}}}
		}
		return s
	})
	body := `{"prompt":"a lake"}`
	key := map[string]string{"X-Idempotency-Key": "slow"}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { postWithKey(h, ctx, "/v1/videos/generations", body, "k", key) })
	<-started
	cancel()
	var retry *httptest.ResponseRecorder
	wg.Go(func() { retry = postWithKey(h, context.Background(), "/v1/videos/generations", body, "k", key) })
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if retry.Code != http.StatusOK || !strings.Contains(retry.Body.String(), `"request_id":"vid-1"`) || creates(u) != 1 {
		t.Fatalf("retry after the first client gave up: %d %s, %d upstream creates", retry.Code, retry.Body, creates(u))
	}
}

func TestVideoCreateRetryAfterAFailureCreatesAgain(t *testing.T) {
	u := newVideoUpstream(map[string]string{"a": "team-a"})
	failures := 1
	u.create = func(string) *llm.Error {
		if failures > 0 {
			failures--
			return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: "bad prompt"}
		}
		return nil
	}
	h := createOnceHandler(t, u)
	key := map[string]string{"X-Idempotency-Key": "k-fail"}
	first := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"x"}`, "k", key)
	again := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"x"}`, "k", key)
	if first.Code != http.StatusBadRequest || again.Code != http.StatusOK || again.Header().Get(replayedHeader) != "" || creates(u) != 1 {
		t.Fatalf("first %d, retry %d %v, %d creates", first.Code, again.Code, again.Header(), creates(u))
	}
}

func TestVideoCreateThatMayHaveRunIsNotRunAgain(t *testing.T) {
	u := newVideoUpstream(map[string]string{"a": "team-a"})
	calls := 0
	u.create = func(string) *llm.Error {
		calls++
		return &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Message: "xAI did not reply to the video request, and the video may have been created"}
	}
	h := createOnceHandler(t, u)
	key := map[string]string{"X-Idempotency-Key": "k-unsure"}
	first := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"x"}`, "k", key)
	again := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"x"}`, "k", key)
	if first.Code < 500 || again.Code != first.Code || again.Body.String() != first.Body.String() || again.Header().Get(replayedHeader) != "true" || calls != 1 {
		t.Fatalf("first %d %s, retry %d %s, %d upstream calls", first.Code, first.Body, again.Code, again.Body, calls)
	}
}

func TestVideoCreateKeyReusedWithAnotherBodyIsRefused(t *testing.T) {
	u := newVideoUpstream(map[string]string{"a": "team-a"})
	h := createOnceHandler(t, u)
	key := map[string]string{"Idempotency-Key": "k-body"}
	first := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"a lake"}`, "k", key)
	other := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"a forest"}`, "k", key)
	if first.Code != http.StatusOK || other.Code != http.StatusUnprocessableEntity || creates(u) != 1 {
		t.Fatalf("first %d, other body %d %s, %d creates", first.Code, other.Code, other.Body, creates(u))
	}
}

func TestVideoCreateReplayKeepsItsOwnCORSHeaders(t *testing.T) {
	u := newVideoUpstream(map[string]string{"a": "team-a"})
	g := videoGeneration(t, u, route.NewState(), videoAccount("a", protocol.CredentialAPIKey))
	g.Config.CORS = CORSConfig{AllowedOrigins: []string{"https://one.example", "https://two.example"}}
	if err := g.Config.CORS.prepare(); err != nil {
		t.Fatal(err)
	}
	src := &swapSource{}
	src.g.Store(g)
	h := NewHandler(src, nil)
	key := map[string]string{"Idempotency-Key": "k-cors"}
	postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"x"}`, "k", map[string]string{"Idempotency-Key": "k-cors", "Origin": "https://one.example"})
	key["Origin"] = "https://two.example"
	again := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"x"}`, "k", key)
	if got := again.Header().Values("Access-Control-Allow-Origin"); len(got) != 1 || got[0] != "https://two.example" || again.Header().Get(replayedHeader) != "true" {
		t.Fatalf("replay CORS origin = %v, headers %v", got, again.Header())
	}
}

func TestVideoCreateThatDidNotRunCanBeRetried(t *testing.T) {
	u := newVideoUpstream(map[string]string{"a": "team-a"})
	failures := 1
	u.create = func(string) *llm.Error {
		if failures > 0 {
			failures--
			return &llm.Error{Code: llm.CodeExtensionUnavailable, Message: "the extension is restarting"}
		}
		return nil
	}
	h := createOnceHandler(t, u)
	key := map[string]string{"X-Idempotency-Key": "k-restart"}
	first := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"x"}`, "k", key)
	again := postWithKey(h, context.Background(), "/v1/videos/generations", `{"prompt":"x"}`, "k", key)
	if first.Code < 500 || again.Code != http.StatusOK || again.Header().Get(replayedHeader) != "" || creates(u) != 1 {
		t.Fatalf("first %d %s, retry %d %v, %d creates", first.Code, first.Body, again.Code, again.Header(), creates(u))
	}
}

func TestVideoCreateMultipartRetryWithAnotherBoundaryIsTheSameRequest(t *testing.T) {
	for _, tc := range []struct{ prompt, changed string }{
		{"blue sky", " sky"},
		{"sky\r\n--blueish", "sky\r\n--ish"},
		{"sky\n--blue\r\nsea", "sky\n--\r\nsea"},
	} {
		u := newVideoUpstream(map[string]string{"a": "team-a"})
		h := createOnceHandler(t, u)
		form := func(boundary, prompt string) *httptest.ResponseRecorder {
			body := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\ngrok-imagine-video\r\n--" + boundary +
				"\r\nContent-Disposition: form-data; name=\"prompt\"\r\n\r\n" + prompt + "\r\n--" + boundary + "--\r\n"
			return postWithKey(h, context.Background(), "/v1/videos", body, "k", map[string]string{
				"Idempotency-Key": "k-form", "Content-Type": "multipart/form-data; boundary=" + boundary})
		}
		first := form("blue", tc.prompt)
		changed := form("blue", tc.changed)
		if changed.Code != http.StatusUnprocessableEntity || changed.Header().Get(replayedHeader) != "" {
			t.Errorf("changed prompt %q: %d %s", tc.changed, changed.Code, changed.Body)
		}
		again := form("orange", tc.prompt)
		if first.Code != http.StatusOK || again.Code != http.StatusOK || again.Body.String() != first.Body.String() ||
			again.Header().Get(replayedHeader) != "true" || creates(u) != 1 {
			t.Errorf("prompt %q: first %d %s, retry %d %s, %d creates", tc.prompt, first.Code, first.Body, again.Code, again.Body, creates(u))
		}
	}
}
