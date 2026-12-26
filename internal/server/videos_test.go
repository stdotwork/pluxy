package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type videoUpstream struct {
	mu     sync.Mutex
	n      int
	team   map[string]string
	owner  map[string]string
	tried  []string
	seen   []llm.Request
	create func(account string) *llm.Error
	fail   map[string]*llm.Error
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
	if e := u.fail[a.ID]; e != nil {
		return fail(e)
	}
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

var idempotencyKeys atomic.Int64

func createVideo(t *testing.T, h http.Handler, path, body, pin string) (id, account string) {
	t.Helper()
	headers := map[string]string{"X-Idempotency-Key": fmt.Sprintf("idem-%d", idempotencyKeys.Add(1))}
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
	h := NewHandler(src, nil)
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
			if req.Model != defaultVideoModel || !strings.HasPrefix(req.Native.Headers["x-idempotency-key"], "idem-") || !strings.Contains(string(req.Native.Body), `"a lake"`) {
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

	h := NewHandler(src, nil)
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
	h := NewHandler(src, nil)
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
	u := newVideoUpstream(map[string]string{"a": "team-a", "b": "team-b"})
	u.create = func(string) *llm.Error {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Status: http.StatusBadRequest,
			Raw: json.RawMessage(`{"code":"invalid-argument","error":"prompt is required","request_id":"vid-9"}`)}
	}
	src := &swapSource{}
	first := videoAccount("a", protocol.CredentialAPIKey)
	first.Priority = 10
	src.g.Store(videoGeneration(t, u, nil, first, videoAccount("b", protocol.CredentialAPIKey)))
	h := NewHandler(src, nil)
	w := postEndpoint(h, "/v1/videos/generations", `{"prompt":""}`, nil)
	if w.Code != http.StatusBadRequest || w.Body.String() != `{"code":"invalid-argument","error":"prompt is required","request_id":"vid-9"}` {
		t.Fatalf("got %d %s, want xAI's own error", w.Code, w.Body)
	}
	u.take()
	u.owner["vid-9"] = "team-b"
	if w := getVideo(h, "vid-9", nil); w.Code != http.StatusOK {
		t.Fatalf("a poll of an id the failed create's error named: %d %s", w.Code, w.Body)
	}
	if tried, _ := u.take(); len(tried) != 2 || tried[1] != "b" {
		t.Fatalf("a poll after a failed create went to %v, want a then b: the failure bound nothing", tried)
	}
	if w := postEndpoint(h, "/v1/videos/generations", `not json`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("a body that is not JSON: got %d %s", w.Code, w.Body)
	}
}

func TestVideoCreateSaysThatPluxyTookTheAccountOut(t *testing.T) {
	u := newVideoUpstream(map[string]string{"a": "team-a"})
	u.create = func(string) *llm.Error {
		return &llm.Error{Code: llm.CodeAccountClosed, Scope: llm.ScopeCredential, Status: http.StatusForbidden, Retryable: true, Message: "Your account has been suspended.",
			Raw: json.RawMessage(`{"code":"permission-denied","error":"Your account has been suspended."}`)}
	}
	src := &swapSource{}
	src.g.Store(videoGeneration(t, u, nil, videoAccount("a", protocol.CredentialAPIKey)))
	h := NewHandler(src, nil)
	var w *httptest.ResponseRecorder
	for range 4 {
		w = postEndpoint(h, "/v1/videos/generations", `{"prompt":"x"}`, nil)
	}
	tried, _ := u.take()
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "pluxy took out every account that serves it") || len(tried) != 3 {
		t.Errorf("the request after %d refusals got %d %s, want the 403 after three to say that pluxy took the account out", len(tried), w.Code, w.Body)
	}
}

func TestVideoPollWhileItsAccountIsHeld(t *testing.T) {
	for _, held := range []string{route.HealthDisabled, route.HealthNeedsLogin} {
		u := newVideoUpstream(map[string]string{"maker": "team-a", "other": "team-b"})
		state := route.NewState()
		src := &swapSource{}
		maker, other := videoAccount("maker", protocol.CredentialAPIKey), videoAccount("other", protocol.CredentialAPIKey)
		src.g.Store(videoGeneration(t, u, state, maker, other))
		h := NewHandler(src, nil)
		id, _ := createVideo(t, h, "/v1/videos/generations", `{"prompt":"x"}`, state.PublicID("maker"))
		u.take()

		maker.Held = held
		src.g.Store(videoGeneration(t, u, state, maker, other))
		w := getVideo(h, id, nil)
		if tried, _ := u.take(); len(tried) != 0 || w.Header().Get(PinHeader) == state.PublicID("other") {
			t.Fatalf("%s maker: poll went to %v and named %q: got %d %s", held, tried, w.Header().Get(PinHeader), w.Code, w.Body)
		}
		says := map[string]string{route.HealthDisabled: "is turned off", route.HealthNeedsLogin: "needs a new sign-in"}[held]
		var reply struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if w.Code != http.StatusNotFound || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Error.Message != `account "`+state.PublicID("maker")+`" `+says {
			t.Fatalf("%s maker: got %d %s, want 404 naming the maker by its public id and saying it %s", held, w.Code, w.Body, says)
		}
		other.Held = held
		src.g.Store(videoGeneration(t, u, state, maker, other))
		w = getVideo(h, "on-no-account", nil)
		if json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Error.Message != "no account can take the request: every account "+says {
			t.Fatalf("%s accounts, a job core does not know: got %d %s", held, w.Code, w.Body)
		}
		other.Held = ""

		maker.Held = ""
		src.g.Store(videoGeneration(t, u, state, maker, other))
		w = getVideo(h, id, nil)
		if tried, _ := u.take(); w.Code != http.StatusOK || len(tried) != 1 || tried[0] != "maker" {
			t.Fatalf("%s maker back in service: got %d %s after %v, want one poll of maker", held, w.Code, w.Body, tried)
		}
	}
}

func TestVideoPollSearchGoesPastAnAccountThatFailed(t *testing.T) {
	quarantined := &llm.Error{Code: llm.CodeExtensionUnavailable, Message: "extension pluxy/claude quarantined"}
	upstream500 := &llm.Error{Code: llm.CodeUpstream, Status: http.StatusInternalServerError, Message: "upstream returned 500"}
	for _, tc := range []struct {
		name string
		bad  route.Account
		fail *llm.Error
	}{
		{"quarantined extension", route.Account{ID: "bad", Extension: "pluxy/claude", Priority: 10, Models: []route.ModelEntry{{Name: "claude-x"}}}, quarantined},
		{"upstream 500", route.Account{ID: "bad", Extension: "pluxy/xai", Priority: 10, Models: []route.ModelEntry{{Name: "grok-imagine-video"}}}, upstream500},
	} {
		u := newVideoUpstream(map[string]string{"bad": "team-b", "owner": "team-a"})
		u.fail = map[string]*llm.Error{"bad": tc.fail}
		u.owner["job-1"] = "team-a"
		state := route.NewState()
		src := &swapSource{}
		src.g.Store(videoGeneration(t, u, state, tc.bad, videoAccount("owner", protocol.CredentialAPIKey)))
		h := NewHandler(src, nil)

		w := getVideo(h, "job-1", nil)
		tried, _ := u.take()
		if w.Code != http.StatusOK || len(tried) != 2 || tried[0] != "bad" || tried[1] != "owner" {
			t.Fatalf("%s: got %d %s after %v, want the owner's reply after bad then owner", tc.name, w.Code, w.Body, tried)
		}

		src.g.Store(videoGeneration(t, u, route.NewState(), tc.bad, videoAccount("owner", protocol.CredentialAPIKey)))
		w = getVideo(h, "on-no-account", nil)
		if tried, _ := u.take(); w.Code == http.StatusNotFound || w.Code == http.StatusOK || len(tried) != 2 {
			t.Fatalf("%s: a job no account answered for, with bad failing, got %d %s after %v; want bad's failure, not a 404", tc.name, w.Code, w.Body, tried)
		}
	}

	u := newVideoUpstream(map[string]string{"bad": "team-b", "owner": "team-a"})
	u.fail = map[string]*llm.Error{"bad": {Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Status: http.StatusBadRequest, Message: "bad request id"}}
	u.owner["job-1"] = "team-a"
	first := videoAccount("bad", protocol.CredentialAPIKey)
	first.Priority = 10
	src := &swapSource{}
	src.g.Store(videoGeneration(t, u, nil, first, videoAccount("owner", protocol.CredentialAPIKey)))
	w := getVideo(NewHandler(src, nil), "job-1", nil)
	if tried, _ := u.take(); w.Code != http.StatusBadRequest || len(tried) != 1 {
		t.Fatalf("a request-scoped failure: got %d %s after %v, want 400 from the first account only", w.Code, w.Body, tried)
	}
}

func TestVideoCreateIsNotSentToASecondAccountAfterATimeout(t *testing.T) {
	for _, path := range []string{"/v1/videos/generations", "/v1/videos/edits", "/v1/videos/extensions"} {
		t.Run(path, func(t *testing.T) {
			u := newVideoUpstream(map[string]string{"a": "team-a", "b": "team-b"})
			u.create = func(account string) *llm.Error {
				if account != "a" {
					return nil
				}
				return &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint, Retryable: true, Message: "upstream response header timeout after 2s"}
			}
			src := &swapSource{}
			first := videoAccount("a", protocol.CredentialAPIKey)
			first.Priority = 10
			src.g.Store(videoGeneration(t, u, nil, first, videoAccount("b", protocol.CredentialAPIKey)))
			w := postEndpoint(NewHandler(src, nil), path, `{"prompt":"a cat","video":{"url":"https://example.com/v.mp4"}}`, nil)
			if tried, _ := u.take(); w.Code == http.StatusOK || !slices.Equal(tried, []string{"a"}) {
				t.Fatalf("got %d %s after %v, want an error after a alone", w.Code, w.Body, tried)
			}
		})
	}
}
