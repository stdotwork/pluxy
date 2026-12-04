package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type videoUpstream struct {
	mu     sync.Mutex
	n      int
	team   map[string]string
	owner  map[string]string
	tried  []string
	seen   []llm.Request
	create func(account string) *llm.Error
}

func newVideoUpstream(team map[string]string) *videoUpstream {
	return &videoUpstream{team: team, owner: map[string]string{}}
}

func (u *videoUpstream) endpoint(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tried = append(u.tried, a.ID)
	u.seen = append(u.seen, req)
	fail := func(e *llm.Error) route.Stream { return &events{evs: []llm.Event{{Type: llm.EventError, Error: e}}} }
	team, serves := u.team[a.ID]
	if !serves || req.Native == nil {
		return fail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "not served"})
	}
	reply := func(body string) route.Stream {
		evs := bodyReply("application/json", body)
		evs[0].Response.Format = req.Native.Format
		return &events{evs: evs}
	}
	if req.Native.Format == llm.FormatXAIVideosRetrieve {
		var in struct {
			RequestID string `json:"request_id"`
		}
		_ = json.Unmarshal(req.Native.Body, &in)
		if u.owner[in.RequestID] != team {
			return fail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Status: http.StatusNotFound,
				ProviderCode: "not-found", Message: "not found", Raw: json.RawMessage(`{"code":"not-found","error":"video ` + in.RequestID + ` not found"}`)})
		}
		return reply(`{"status":"done","video":{"url":"https://vidgen.example/` + in.RequestID + `.mp4","duration":8,"respect_moderation":true},"model":"grok-imagine-video"}`)
	}
	if u.create != nil {
		if e := u.create(a.ID); e != nil {
			return fail(e)
		}
	}
	u.n++
	id := fmt.Sprintf("vid-%d", u.n)
	u.owner[id] = team
	return reply(`{"request_id":"` + id + `"}`)
}

func (u *videoUpstream) take() ([]string, []llm.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()
	tried, seen := u.tried, u.seen
	u.tried, u.seen = nil, nil
	return tried, seen
}

func videoGeneration(t *testing.T, u *videoUpstream, state *route.State, accounts ...route.Account) *Generation {
	t.Helper()
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("a video request went to generate")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	router, err := route.New(route.Config{}, accounts, gen, state)
	if err != nil {
		t.Fatal(err)
	}
	return &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Endpoint: u.endpoint}
}

func videoAccount(id, kind string) route.Account {
	return route.Account{ID: id, Extension: "pluxy/xai", Kind: kind, Models: []route.ModelEntry{{Name: "grok-imagine-video"}}}
}

func getVideo(h http.Handler, id string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/videos/"+id, nil)
	r.Header.Set("Authorization", "Bearer k")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	h.ServeHTTP(w, r)
	return w
}

func createVideo(t *testing.T, h http.Handler, path, body, pin string) (id, account string) {
	t.Helper()
	headers := map[string]string{"X-Idempotency-Key": "idem-1"}
	if pin != "" {
		headers[PinHeader] = pin
	}
	w := postEndpoint(h, path, body, headers)
	var reply struct {
		RequestID string `json:"request_id"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.RequestID == "" {
		t.Fatalf("%s: got %d %s", path, w.Code, w.Body)
	}
	return reply.RequestID, w.Header().Get(PinHeader)
}

func TestVideoPollGoesToTheAccountThatMadeIt(t *testing.T) {
	u := newVideoUpstream(map[string]string{"a": "team-a", "b": "team-b"})
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(videoGeneration(t, u, state, videoAccount("a", protocol.CredentialAPIKey), videoAccount("b", protocol.CredentialAPIKey)))
	h := NewHandler(src)
	public := map[string]string{state.PublicID("a"): "a", state.PublicID("b"): "b"}

	for _, path := range []string{"/v1/videos/generations", "/v1/videos/edits", "/v1/videos/extensions"} {
		for _, pin := range []string{"", "b", "a"} {
			if pin != "" {
				pin = state.PublicID(pin)
			}
			id, named := createVideo(t, h, path, `{"prompt":"a lake","video":{"url":"https://example.com/v.mp4"}}`, pin)
			maker := public[named]
			tried, seen := u.take()
			if len(tried) != 1 || tried[0] != maker || pin != "" && named != pin {
				t.Fatalf("%s: tried %v, reply names %q", path, tried, maker)
			}
			req := seen[0]
			if req.Model != defaultVideoModel || req.Native.Headers["x-idempotency-key"] != "idem-1" || !strings.Contains(string(req.Native.Body), `"a lake"`) {
				t.Fatalf("%s: create request = %+v %+v", path, req, req.Native)
			}
			for range 3 {
				w := getVideo(h, id, nil)
				tried, seen := u.take()
				if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"done"`) || public[w.Header().Get(PinHeader)] != maker {
					t.Fatalf("%s poll: got %d %s from %q", path, w.Code, w.Body, w.Header().Get(PinHeader))
				}
				if len(tried) != 1 || tried[0] != maker {
					t.Fatalf("%s poll went to %v, want only %s", path, tried, maker)
				}
				if req := seen[0]; req.Model != "" || req.Native.Format != llm.FormatXAIVideosRetrieve || string(req.Native.Body) != `{"request_id":"`+id+`"}` {
					t.Fatalf("%s poll request = %+v %s", path, req, req.Native.Body)
				}
			}
		}
	}

	id, named := createVideo(t, h, "/v1/videos/generations", `{"model":"grok-imagine-video","prompt":"x"}`, "")
	maker := public[named]
	u.take()
	other := map[string]string{"a": "b", "b": "a"}[maker]
	w := getVideo(h, id, map[string]string{PinHeader: other})
	if tried, _ := u.take(); w.Code != http.StatusNotFound || len(tried) != 1 || tried[0] != other {
		t.Fatalf("poll pinned by the client to %s: got %d %s after %v", other, w.Code, w.Body, tried)
	}
}

func TestVideoPollFindsAJobCoreDoesNotKnow(t *testing.T) {
	u := newVideoUpstream(map[string]string{"key": "team-a", "login": "team-b"})
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(videoGeneration(t, u, state, videoAccount("key", protocol.CredentialAPIKey), videoAccount("login", protocol.CredentialOAuth),
		route.Account{ID: "chat", Extension: "pluxy/claude", Models: []route.ModelEntry{{Name: "claude-x"}}}))
	u.owner["started-elsewhere"] = "team-a"

	h := NewHandler(src)
	w := getVideo(h, "started-elsewhere", nil)
	tried, _ := u.take()
	if w.Code != http.StatusOK || w.Header().Get(PinHeader) != state.PublicID("key") || tried[len(tried)-1] != "key" {
		t.Fatalf("unknown job: got %d %s from %q after %v", w.Code, w.Body, w.Header().Get(PinHeader), tried)
	}
	if blocks := state.Saved(time.Now()); len(blocks) != 0 {
		t.Fatalf("accounts that answered not found were held back: %+v", blocks)
	}
	w = getVideo(h, "started-elsewhere", nil)
	if tried, _ := u.take(); w.Code != http.StatusOK || len(tried) != 1 || tried[0] != "key" {
		t.Fatalf("second poll went to %v, want only key", tried)
	}

	w = getVideo(h, "nobody-has-it", nil)
	tried, _ = u.take()
	if w.Code != http.StatusNotFound || len(tried) != 3 {
		t.Fatalf("job on no account: got %d %s after %v", w.Code, w.Body, tried)
	}
	var body struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code != "not-found" || !strings.Contains(body.Error, "nobody-has-it") {
		t.Fatalf("not found body = %s", w.Body)
	}
	if blocks := state.Saved(time.Now()); len(blocks) != 0 {
		t.Fatalf("accounts were held back after a 404: %+v", blocks)
	}
	w = getVideo(h, "nobody-has-it", nil)
	if tried, _ := u.take(); w.Code != http.StatusNotFound || len(tried) != 3 {
		t.Fatalf("second 404: got %d after %v", w.Code, tried)
	}
}

func TestVideoPollAfterItsAccountIsGone(t *testing.T) {
	u := newVideoUpstream(map[string]string{"old": "team-a", "readded": "team-a", "other": "team-b"})
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(videoGeneration(t, u, state, videoAccount("old", protocol.CredentialAPIKey)))
	h := NewHandler(src)
	id, _ := createVideo(t, h, "/v1/videos/generations", `{"prompt":"x"}`, "")
	u.take()

	src.g.Store(videoGeneration(t, u, state, videoAccount("other", protocol.CredentialAPIKey), videoAccount("readded", protocol.CredentialAPIKey)))
	w := getVideo(h, id, nil)
	tried, _ := u.take()
	if w.Code != http.StatusOK || w.Header().Get(PinHeader) != state.PublicID("readded") || tried[len(tried)-1] != "readded" {
		t.Fatalf("got %d %s from %q after %v", w.Code, w.Body, w.Header().Get(PinHeader), tried)
	}
}

func TestVideoCreateFailureBindsNothing(t *testing.T) {
	u := newVideoUpstream(map[string]string{"a": "team-a"})
	u.create = func(string) *llm.Error {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Status: http.StatusBadRequest,
			Raw: json.RawMessage(`{"code":"invalid-argument","error":"prompt is required"}`)}
	}
	src := &swapSource{}
	src.g.Store(videoGeneration(t, u, nil, videoAccount("a", protocol.CredentialAPIKey)))
	h := NewHandler(src)
	w := postEndpoint(h, "/v1/videos/generations", `{"prompt":""}`, nil)
	if w.Code != http.StatusBadRequest || w.Body.String() != `{"code":"invalid-argument","error":"prompt is required"}` {
		t.Fatalf("got %d %s, want xAI's own error", w.Code, w.Body)
	}
	if w := postEndpoint(h, "/v1/videos/generations", `not json`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("a body that is not JSON: got %d %s", w.Code, w.Body)
	}
}
