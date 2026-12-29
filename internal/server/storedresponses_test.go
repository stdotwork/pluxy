package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func nobodyHeldBack(t *testing.T, state *route.State) {
	t.Helper()
	if blocks := state.Saved(time.Now()); len(blocks) != 0 {
		t.Fatalf("accounts that answered not here were held back: %+v", blocks)
	}
}

func openAIError(t *testing.T, body string) (string, string, string) {
	t.Helper()
	var reply struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		t.Fatalf("error body %s: %v", body, err)
	}
	return reply.Error.Message, reply.Error.Type, reply.Error.Code
}

func TestBackgroundResponsesStayOnTheirAccount(t *testing.T) {
	shortKeepAlive(t, time.Millisecond)
	u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b"})
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, state, restAccount("a", 10), restAccount("b", 0)))
	h := NewHandler(src, nil)
	pinB := map[string]string{PinHeader: state.PublicID("b")}

	create := `{"model":"gpt-test","background":true,"input":"hi"}`
	id := replyID(t, restCall(h, http.MethodPost, "/v1/responses", "application/json", []byte(create), pinB))
	calls := onlyTried(t, u, "the background create", "b")
	if calls[0].Method != http.MethodPost || calls[0].Path != "responses" || string(calls[0].Body) != create {
		t.Fatalf("the background create went as %+v", calls[0])
	}

	u.pause = 20 * time.Millisecond
	w := restCall(h, http.MethodGet, "/v1/responses/"+id+"?stream=true&starting_after=2", "", nil, nil)
	calls = onlyTried(t, u, "the stream poll", "b")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/event-stream" ||
		w.Body.String() != "data: {\"sequence_number\":3}\n\ndata: {\"sequence_number\":4}\n\n" || calls[0].Query != "stream=true&starting_after=2" {
		t.Fatalf("stream poll: %d %q %q, query %q", w.Code, w.Header().Get("Content-Type"), w.Body, calls[0].Query)
	}
	u.pause = 0
	for _, call := range []struct{ method, path, want string }{
		{http.MethodGet, "/v1/responses/" + id, `"status":"completed"`},
		{http.MethodPost, "/v1/responses/" + id + "/cancel", `"status":"cancelled"`},
		{http.MethodGet, "/v1/responses/" + id + "/input_items?limit=5", `"msg_1"`},
		{http.MethodDelete, "/v1/responses/" + id, `"deleted":true`},
	} {
		w := restCall(h, call.method, call.path, "", nil, nil)
		onlyTried(t, u, call.method+" "+call.path, "b")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), call.want) {
			t.Fatalf("%s %s: %d %s", call.method, call.path, w.Code, w.Body)
		}
	}

	w = restCall(h, http.MethodGet, "/v1/responses/"+id, "", nil, nil)
	tried, _ := u.take()
	if w.Code != http.StatusNotFound || !slices.Equal(tried, []string{"a", "b"}) {
		t.Fatalf("a deleted response: %d %s after %v, want 404 after asking every account", w.Code, w.Body, tried)
	}
	if msg, typ, code := openAIError(t, w.Body.String()); msg != "No such object: "+id || typ != "invalid_request_error" || code != "not_found" {
		t.Fatalf("a deleted response: %s, want the upstream's 404 in OpenAI's shape", w.Body)
	}
	nobodyHeldBack(t, state)

	w = restCall(h, http.MethodPost, "/v1/responses", "application/json", []byte(`{"model":"gpt-test","background":true,"stream":true,"input":"hi"}`), pinB)
	onlyTried(t, u, "a streamed background create", "b")
	streamed := strings.Split(w.Body.String(), `"response":{"id":"`)[1]
	streamed = streamed[:strings.Index(streamed, `"`)]
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/event-stream" || !strings.HasPrefix(w.Body.String(), "event: response.created\r\ndata: ") ||
		!strings.HasSuffix(w.Body.String(), "\r\n\r\nevent: response.queued\ndata: {\"sequence_number\":1}\n\n") {
		t.Fatalf("streamed create: %d %q", w.Code, w.Body)
	}
	restCall(h, http.MethodGet, "/v1/responses/"+streamed, "", nil, nil)
	onlyTried(t, u, "a retrieve of the streamed create", "b")

	for _, alias := range []string{"/responses", "/backend-api/codex/responses"} {
		id := replyID(t, restCall(h, http.MethodPost, alias, "application/json", []byte(create), pinB))
		onlyTried(t, u, "a background create on "+alias, "b")
		restCall(h, http.MethodGet, "/v1/responses/"+id, "", nil, nil)
		onlyTried(t, u, "a retrieve of the create on "+alias, "b")
	}

	follow := replyID(t, restCall(h, http.MethodPost, "/v1/responses", "application/json",
		[]byte(`{"model":"gpt-test","background":true,"previous_response_id":"`+streamed+`","input":"more"}`), nil))
	onlyTried(t, u, "a background create continuing b's response", "b")
	restCall(h, http.MethodGet, "/v1/responses/"+follow, "", nil, nil)
	onlyTried(t, u, "its retrieve", "b")
}

func TestBackgroundResponseNeedsAResponsesWire(t *testing.T) {
	u := newRESTUpstream(map[string]string{"chat": "team-a", "responses": "team-b"})
	u.refuse = func(account string) bool { return account == "chat" }
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, state, restAccount("chat", 10), restAccount("responses", 0)))
	h := NewHandler(src, nil)
	create := []byte(`{"model":"gpt-test","background":true,"input":"hi"}`)

	w := restCall(h, http.MethodPost, "/v1/responses", "application/json", create, nil)
	if tried, _ := u.take(); w.Code != http.StatusOK || !slices.Equal(tried, []string{"chat", "responses"}) {
		t.Fatalf("background create: %d %s after %v, want the Responses account after the Chat one", w.Code, w.Body, tried)
	}
	u.refuse = func(string) bool { return true }
	w = restCall(h, http.MethodPost, "/v1/responses", "application/json", create, nil)
	msg, typ, _ := openAIError(t, w.Body.String())
	if w.Code != http.StatusBadRequest || typ != "invalid_request_error" ||
		msg != "no account can serve a background response: this account's upstream speaks Chat Completions, which does not serve background responses" {
		t.Fatalf("background create no account serves: %d %s", w.Code, w.Body)
	}
	nobodyHeldBack(t, state)
}

func TestGeneratePinsByPreviousResponse(t *testing.T) {
	u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b"})
	u.passthrough = true
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, u.generate, state, restAccount("a", 10), restAccount("b", 0)))
	h := NewHandler(src, nil)
	pinB := map[string]string{PinHeader: state.PublicID("b")}
	stored := func(body string) string {
		t.Helper()
		id := replyID(t, postEndpoint(h, "/v1/responses", body, pinB))
		onlyTried(t, u, "the first turn", "b")
		if !strings.HasPrefix(id, "resp_upstream") {
			t.Fatalf("the client got id %q, want the upstream's", id)
		}
		return id
	}
	next := func(id string) string {
		return `{"model":"gpt-test","previous_response_id":"` + id + `","input":"more"}`
	}

	onB := stored(`{"model":"gpt-test","input":"hi"}`)
	for _, field := range []string{"previous_response_id", `previous\u005fresponse_id`} {
		body := strings.Replace(next(onB), "previous_response_id", field, 1)
		for _, path := range []string{"/v1/responses", "/v1/responses/compact", "/v1/responses/input_tokens", "/responses"} {
			if w := postEndpoint(h, path, body, nil); w.Code != http.StatusOK {
				t.Fatalf("%s continuing b's response with %s: %d %s", path, field, w.Code, w.Body)
			}
			onlyTried(t, u, path+" continuing b's response with "+field, "b")
		}
		postEndpoint(h, "/v1/responses", body, map[string]string{PinHeader: state.PublicID("a")})
		onlyTried(t, u, "a continuation the client pinned to a with "+field, "a")
	}

	for _, tc := range []struct{ name, body string }{
		{"store false", `{"model":"gpt-test","input":"hi","store":false}`},
		{"a translated reply", `{"model":"gpt-test","input":"hi"}`},
	} {
		u.passthrough = tc.name != "a translated reply"
		id := stored(tc.body)
		u.passthrough = true
		postEndpoint(h, "/v1/responses", next(id), nil)
		if tried, _ := u.take(); len(tried) == 0 || tried[0] != "a" {
			t.Errorf("%s: the continuation went to %v, want it unpinned (a first)", tc.name, tried)
		}
	}

	for _, path := range []string{"/v1/responses", "/v1/responses/compact", "/v1/responses/input_tokens"} {
		w := postEndpoint(h, path, next("resp_nowhere"), nil)
		tried, _ := u.take()
		msg, typ, code := openAIError(t, w.Body.String())
		if w.Code != http.StatusBadRequest || !slices.Equal(tried, []string{"a", "b"}) || msg != "Previous response with id 'resp_nowhere' not found." ||
			typ != "invalid_request_error" || code != "previous_response_not_found" {
			t.Errorf("%s with an unknown previous response: %d %s after %v, want the upstream's 400 after asking every account", path, w.Code, w.Body, tried)
		}
	}
	u.owner["resp_found"] = "team-b"
	if w := postEndpoint(h, "/v1/responses", next("resp_found"), nil); w.Code != http.StatusOK {
		t.Fatalf("a previous response core does not know: %d %s", w.Code, w.Body)
	}
	if tried, _ := u.take(); !slices.Equal(tried, []string{"a", "b"}) {
		t.Fatalf("a previous response core does not know went to %v, want a, then b", tried)
	}
	nobodyHeldBack(t, state)
}

func TestSuffixedResponsesOnlyBindConfirmedUpstreamIDs(t *testing.T) {
	const request = `{"model":"gpt-test(high)","input":"hi"}`
	const completed = `{"id":"resp_1","object":"response","status":"completed","model":"gpt-test","output":[]}`
	for _, tc := range []struct {
		name, body, raw string
		bind            bool
	}{
		{"native", request, completed, true},
		{"incomplete", request, `{"id":"resp_1","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}`, true},
		{"store false", `{"model":"gpt-test(high)","input":"hi","store":false}`, completed, false},
		{"upstream did not store", request, `{"id":"resp_1","object":"response","status":"completed","store":false}`, false},
		{"synthetic", request, "", false},
		{"different id", request, `{"id":"resp_other","object":"response","status":"completed"}`, false},
		{"failed", request, `{"id":"resp_1","object":"response","status":"failed"}`, false},
		{"interrupted stream", `{"model":"gpt-test(high)","input":"hi","stream":true}`, `{"type":"response.failed","response":{"id":"resp_1","object":"response","status":"failed"}}`, false},
		{"no suffix", `{"model":"gpt-test","input":"hi"}`, completed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			send := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
				evs := hello(req)
				evs[0].Response = &llm.ResponseInfo{ID: "resp_1", Model: "gpt-test", Format: llm.FormatOpenAIResponses,
					Translation: &llm.Translation{From: llm.FormatOpenAIResponses, To: llm.FormatOpenAIResponses}}
				if req.Stream {
					evs[0].Raw = json.RawMessage(`{"type":"response.created","response":{"id":"resp_1","object":"response","status":"in_progress"}}`)
					evs = evs[:1]
					return &events{evs: append(evs, llm.Event{Type: llm.EventError, Error: &llm.Error{
						Code: llm.CodeUpstream, Message: "response failed", Raw: json.RawMessage(tc.raw)}})}
				}
				evs[len(evs)-1].Raw = json.RawMessage(tc.raw)
				return &events{evs: evs}
			}
			state := route.NewState()
			g := restGeneration(t, newRESTUpstream(nil), send, state, restAccount("a", 0))
			store := NewBindings()
			h := NewHandler(fixedSource{g}, store)
			w := postEndpoint(h, "/v1/responses", tc.body, nil)
			if strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
				if !strings.Contains(w.Body.String(), "response.failed") {
					t.Fatalf("failed stream: %s", w.Body)
				}
			} else {
				replyID(t, w)
			}
			got := store.Saved()
			if tc.bind {
				if len(got) != 1 || got[0].ID != "resp_1" || got[0].Account != state.PublicID("a") || got[0].Model != "gpt-test" {
					t.Errorf("bindings %+v, want resp_1 on a with model gpt-test", got)
				}
			} else if len(got) != 0 {
				t.Errorf("unexpected bindings %+v", got)
			}
		})
	}
}

func TestInputTokensAfterAnAccountSaidThePreviousResponseIsNotThere(t *testing.T) {
	for _, order := range [][]string{{"responses", "chat"}, {"chat", "responses"}} {
		u := newRESTUpstream(map[string]string{"responses": "team-a", "chat": "team-b"})
		u.cannotCount = func(account string) bool { return account == "chat" }
		src := &swapSource{}
		src.g.Store(restGeneration(t, u, nil, nil, restAccount(order[0], 10), restAccount(order[1], 0)))
		w := postEndpoint(NewHandler(src, nil), "/v1/responses/input_tokens", `{"model":"gpt-test","previous_response_id":"resp_nowhere","input":"the previous turns are long"}`, nil)
		tried, _ := u.take()
		if w.Code == http.StatusOK || !slices.Equal(tried, order) {
			t.Errorf("%v: %d %s after %v, want the not-here error, not core's estimate", order, w.Code, w.Body, tried)
			continue
		}
		if _, _, code := openAIError(t, w.Body.String()); code != "previous_response_not_found" {
			t.Errorf("%v: %d %s, want the upstream's previous_response_not_found", order, w.Code, w.Body)
		}
	}
}

func TestOpenAIRequestNamingAResourceOnAHeldAccount(t *testing.T) {
	for _, held := range []string{route.HealthDisabled, route.HealthNeedsLogin} {
		u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b"})
		u.passthrough = true
		state := route.NewState()
		src := &swapSource{}
		a, b := restAccount("a", 10), restAccount("b", 0)
		src.g.Store(restGeneration(t, u, u.generate, state, a, b))
		h := NewHandler(src, nil)
		pinB := map[string]string{PinHeader: state.PublicID("b")}
		response := replyID(t, postEndpoint(h, "/v1/responses", `{"model":"gpt-test","input":"hi"}`, pinB))
		file := replyID(t, restCall(h, http.MethodPost, "/v1/files", "text/plain", []byte("x"), pinB))
		u.take()

		for _, tc := range []struct{ name, path, body string }{
			{"a Responses previous_response_id", "/v1/responses", `{"model":"gpt-test","previous_response_id":"` + response + `","input":"more"}`},
			{"a Chat file_id", "/v1/chat/completions", `{"model":"gpt-test","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"file","file":{"file_id":"` + file + `"}}]}]}`},
		} {
			b.Held = held
			src.g.Store(restGeneration(t, u, u.generate, state, a, b))
			w := postEndpoint(h, tc.path, tc.body, nil)
			if tried, _ := u.take(); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "cannot serve model") || len(tried) != 0 {
				t.Errorf("%s on a %s account: %d %s after %v, want the held account's error and no upstream call", tc.name, held, w.Code, w.Body, tried)
			}

			b.Held = ""
			src.g.Store(restGeneration(t, u, u.generate, state, a, b))
			if w := postEndpoint(h, tc.path, tc.body, nil); w.Code != http.StatusOK {
				t.Errorf("%s with b back in service: %d %s", tc.name, w.Code, w.Body)
			}
			if tried, _ := u.take(); !slices.Equal(tried, []string{"b"}) {
				t.Errorf("%s with b back in service went to %v, want only b, which core kept it on", tc.name, tried)
			}
		}
	}
}

func TestAContinuationNoAccountHasStaysOffOtherExtensions(t *testing.T) {
	other := restAccount("other", 0)
	other.Extension = "pluxy/codex"
	for _, path := range []string{"/v1/responses", "/v1/responses/compact", "/v1/responses/input_tokens"} {
		u := newRESTUpstream(map[string]string{"a": "team-a"})
		chain := route.Config{Chains: map[string][]route.Step{"gpt-test": {{Model: "gpt-test", Provider: "pluxy/openai-compatible"}, {Model: "gpt-test", Provider: "pluxy/codex"}}}}
		router, err := route.New(chain, []route.Account{restAccount("a", 10), other}, u.generate, nil)
		if err != nil {
			t.Fatal(err)
		}
		src := &swapSource{}
		src.g.Store(&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: u.generate, Endpoint: u.endpoint})
		for _, field := range []string{"previous_response_id", `previous\u005fresponse_id`} {
			w := postEndpoint(NewHandler(src, nil), path, `{"model":"gpt-test","`+field+`":"resp_nowhere","input":"more"}`, nil)
			tried, _ := u.take()
			if w.Code == http.StatusOK || !slices.Equal(tried, []string{"a"}) {
				t.Errorf("%s with %s: %d %s after %v, want a's not-here error and no call to the other extension's account", path, field, w.Code, w.Body, tried)
				continue
			}
			if _, _, code := openAIError(t, w.Body.String()); code != "previous_response_not_found" {
				t.Errorf("%s with %s: %d %s, want the upstream's previous_response_not_found", path, field, w.Code, w.Body)
			}
		}
	}
}

func TestAContinuationGoesOnToItsOwnExtensionOnlyUnderReject(t *testing.T) {
	u := newRESTUpstream(map[string]string{"a": "team-a", "chat": "team-b"})
	u.refuse = func(account string) bool { return account == "chat" }
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, u.generate, nil, restAccount("a", 10), restAccount("chat", 0)))
	w := postEndpoint(NewHandler(src, nil), "/v1/responses", `{"model":"gpt-test","previous_response_id":"resp_nowhere","input":"more"}`, nil)
	u.mu.Lock()
	tried, reqs := u.tried, u.reqs
	u.mu.Unlock()
	if !slices.Equal(tried, []string{"a", "chat"}) || reqs[0].DropPolicy == llm.DropReject || reqs[1].DropPolicy != llm.DropReject {
		t.Fatalf("tried %v with drop policies %q, %q; want a as sent, then chat under reject", tried, reqs[0].DropPolicy, reqs[1].DropPolicy)
	}
	if _, _, code := openAIError(t, w.Body.String()); w.Code == http.StatusOK || code != "previous_response_not_found" {
		t.Fatalf("got %d %s, want a's not-here error rather than chat's refusal", w.Code, w.Body)
	}
}
