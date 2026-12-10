package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type videoHosts struct {
	mu      sync.Mutex
	n       int
	xai     map[string]bool
	owner   map[string]string
	tried   []string
	reqs    []llm.Request
	content []byte
}

func newVideoHosts(xai ...string) *videoHosts {
	u := &videoHosts{xai: map[string]bool{}, owner: map[string]string{}, content: allBytes()}
	for _, id := range xai {
		u.xai[id] = true
	}
	return u
}

func (u *videoHosts) endpoint(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tried = append(u.tried, a.ID)
	u.reqs = append(u.reqs, req)
	format := req.Native.Format
	unsupported := func() route.Stream {
		return restFail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "not served"})
	}
	notHere := func(id string) route.Stream {
		raw := `{"error":{"message":"No such video: ` + id + `","type":"invalid_request_error","param":"video_id","code":null}}`
		if u.xai[a.ID] {
			raw = `{"code":"not-found","error":"video ` + id + ` not found"}`
		}
		return restFail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Status: http.StatusNotFound,
			Message: "No such video: " + id, Raw: json.RawMessage(raw)})
	}
	reply := func(body string) route.Stream {
		evs := bodyReply("application/json", body)
		evs[0].Response.Format = format
		return &events{evs: evs}
	}
	made := func(prefix string) string {
		u.n++
		id := fmt.Sprintf("%s%d", prefix, u.n)
		u.owner[id] = a.ID
		return id
	}
	job := func() route.Stream {
		if u.xai[a.ID] {
			return reply(`{"request_id":"` + made("xai-") + `"}`)
		}
		return reply(`{"id":"` + made("video_") + `","object":"video","status":"queued","expires_at":null}`)
	}
	var in struct {
		RequestID string `json:"request_id"`
		Video     struct {
			ID string `json:"id"`
		} `json:"video"`
	}
	_ = json.Unmarshal(req.Native.Body, &in)
	switch format {
	case llm.FormatXAIVideosGenerations:
		if !u.xai[a.ID] {
			return unsupported()
		}
		return job()
	case llm.FormatXAIVideosEdits, llm.FormatXAIVideosExtensions:
		if in.Video.ID != "" && u.owner[in.Video.ID] != a.ID {
			return notHere(in.Video.ID)
		}
		return job()
	case llm.FormatXAIVideosRetrieve:
		if u.owner[in.RequestID] != a.ID {
			return notHere(in.RequestID)
		}
		return reply(`{"id":"` + in.RequestID + `","status":"completed"}`)
	}
	if format != llm.FormatOpenAIREST || u.xai[a.ID] {
		return unsupported()
	}
	var call llm.OpenAIREST
	_ = json.Unmarshal(req.Native.Body, &call)
	segments := strings.Split(call.Path, "/")
	if len(segments) > 1 && u.owner[segments[1]] != a.ID {
		return notHere(segments[1])
	}
	switch op := call.Method + " " + segments[0]; {
	case op == "POST files":
		return reply(`{"id":"` + made("file-") + `","object":"file"}`)
	case op == "POST videos" && (len(segments) == 1 || segments[2] == "remix"):
		return job()
	case op == "GET videos" && len(segments) == 1:
		var ids []string
		for id, owner := range u.owner {
			if owner == a.ID && strings.HasPrefix(id, "video_") {
				ids = append(ids, `{"id":"`+id+`"}`)
			}
		}
		sort.Strings(ids)
		return reply(`{"object":"list","data":[` + strings.Join(ids, ",") + `]}`)
	case op == "GET videos" && segments[2] == "content":
		evs := restReply("video/mp4", base64.StdEncoding.EncodeToString(u.content))
		return &events{evs: evs}
	case op == "DELETE videos":
		delete(u.owner, segments[1])
		return reply(`{"id":"` + segments[1] + `","object":"video.deleted","deleted":true}`)
	}
	return restFail(&llm.Error{Code: llm.CodeInternal, Message: "the fake host has no route " + call.Method + " " + call.Path})
}

func (u *videoHosts) take() ([]string, []llm.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()
	tried, reqs := u.tried, u.reqs
	u.tried, u.reqs = nil, nil
	return tried, reqs
}

func (u *videoHosts) only(t *testing.T, what, want string) llm.Request {
	t.Helper()
	tried, reqs := u.take()
	if len(tried) != 1 || tried[0] != want {
		t.Fatalf("%s went to %v, want only %s", what, tried, want)
	}
	return reqs[0]
}

func (u *videoHosts) all(t *testing.T, what string, want ...string) {
	t.Helper()
	tried, _ := u.take()
	slices.Sort(tried)
	slices.Sort(want)
	if !slices.Equal(tried, want) {
		t.Fatalf("%s tried %v, want %v", what, tried, want)
	}
}

func soraAccount(id string, priority int) route.Account {
	return route.Account{ID: id, Extension: "pluxy/openai-compatible", Kind: protocol.CredentialAPIKey, Priority: priority,
		Models: []route.ModelEntry{{Name: "sora-test"}}}
}

func videoHostsHandler(t *testing.T, u *videoHosts, state *route.State, accounts ...route.Account) (http.Handler, *swapSource) {
	t.Helper()
	src := &swapSource{}
	src.g.Store(videoHostsGeneration(t, u, state, accounts...))
	return NewHandler(src, nil), src
}

func videoHostsGeneration(t *testing.T, u *videoHosts, state *route.State, accounts ...route.Account) *Generation {
	t.Helper()
	g := restGeneration(t, &restUpstream{}, nil, state, accounts...)
	g.Endpoint = u.endpoint
	return g
}

func postJSON(h http.Handler, path, body string, headers map[string]string) (int, string, string) {
	w := restCall(h, http.MethodPost, path, "application/json", []byte(body), headers)
	return w.Code, w.Body.String(), w.Header().Get(PinHeader)
}

func createdJob(t *testing.T, h http.Handler, path, body string, headers map[string]string) string {
	t.Helper()
	w := restCall(h, http.MethodPost, path, "application/json", []byte(body), headers)
	var reply struct {
		ID        string `json:"id"`
		RequestID string `json:"request_id"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.ID+reply.RequestID == "" {
		t.Fatalf("%s: got %d %s", path, w.Code, w.Body)
	}
	return reply.ID + reply.RequestID
}

type openAINotFound struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Param   string `json:"param"`
	} `json:"error"`
}

func wantOpenAINotFound(t *testing.T, what string, code int, body []byte, id string) {
	t.Helper()
	var missing openAINotFound
	if code != http.StatusNotFound || json.Unmarshal(body, &missing) != nil || missing.Error.Message != "No such video: "+id ||
		missing.Error.Type != "invalid_request_error" || missing.Error.Param != "video_id" {
		t.Fatalf("%s: got %d %s, want the host's 404 in OpenAI's shape", what, code, body)
	}
}

func wantNobodyHeld(t *testing.T, state *route.State) {
	t.Helper()
	if blocks := state.Saved(time.Now()); len(blocks) != 0 {
		t.Fatalf("accounts that answered not found were held back: %+v", blocks)
	}
}

func TestOpenAIVideosStayOnTheirAccount(t *testing.T) {
	u := newVideoHosts()
	state := route.NewState()
	h, _ := videoHostsHandler(t, u, state, soraAccount("a", 0), soraAccount("b", 0))

	for _, maker := range []string{"a", "b"} {
		pin := map[string]string{PinHeader: state.PublicID(maker)}
		id := createdJob(t, h, "/v1/videos", `{"model":"sora-test","prompt":"a lake"}`, pin)
		if req := u.only(t, "the create", maker); req.Model != "sora-test" || req.Native.Format != llm.FormatOpenAIREST {
			t.Fatalf("create request = %+v", req)
		}
		for range 2 {
			w := restCall(h, http.MethodGet, "/v1/videos/"+id, "", nil, nil)
			req := u.only(t, "a retrieve", maker)
			if w.Code != http.StatusOK || req.Native.Format != llm.FormatXAIVideosRetrieve || string(req.Native.Body) != `{"request_id":"`+id+`"}` {
				t.Fatalf("retrieve: %d %s, request %s", w.Code, w.Body, req.Native.Body)
			}
		}
		w := restCall(h, http.MethodGet, "/v1/videos/"+id+"/content?variant=thumbnail&index=0", "", nil, nil)
		var call llm.OpenAIREST
		_ = json.Unmarshal(u.only(t, "the content", maker).Native.Body, &call)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "video/mp4" || !bytes.Equal(w.Body.Bytes(), u.content) {
			t.Fatalf("content: %d %q, %d bytes, want the video's %d bytes", w.Code, w.Header().Get("Content-Type"), w.Body.Len(), len(u.content))
		}
		if call.Method != http.MethodGet || call.Path != "videos/"+id+"/content" || call.Query != "variant=thumbnail&index=0" {
			t.Fatalf("content call = %+v", call)
		}
		remixed := createdJob(t, h, "/v1/videos/"+id+"/remix", `{"prompt":"at night"}`, nil)
		u.only(t, "the remix", maker)
		restCall(h, http.MethodGet, "/v1/videos/"+remixed, "", nil, nil)
		u.only(t, "a retrieve of the remix", maker)

		other := map[string]string{"a": "b", "b": "a"}[maker]
		w = restCall(h, http.MethodGet, "/v1/videos/"+id+"/content", "", nil, map[string]string{PinHeader: state.PublicID(other)})
		u.only(t, "a content call the client pinned elsewhere", other)
		if w.Code != http.StatusNotFound {
			t.Fatalf("content pinned elsewhere: %d %s", w.Code, w.Body)
		}

		w = restCall(h, http.MethodDelete, "/v1/videos/"+id, "", nil, nil)
		u.only(t, "the delete", maker)
		if w.Code != http.StatusOK {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}
		w = restCall(h, http.MethodGet, "/v1/videos/"+id, "", nil, nil)
		u.all(t, "a deleted video", "a", "b")
		wantOpenAINotFound(t, "a deleted video", w.Code, w.Body.Bytes(), id)
	}
	wantNobodyHeld(t, state)

	u.owner["video_listed"] = "b"
	if w := restCall(h, http.MethodGet, "/v1/videos?limit=5", "", nil, map[string]string{PinHeader: state.PublicID("b")}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "video_listed") {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	u.take()
	restCall(h, http.MethodGet, "/v1/videos/video_listed/content", "", nil, nil)
	u.only(t, "the content of a listed video", "b")
}

func TestOpenAIVideoMultipartCreateRoutesByItsModelField(t *testing.T) {
	u := newVideoHosts()
	other := soraAccount("a", 10)
	other.Models = []route.ModelEntry{{Name: "another-model"}}
	h, _ := videoHostsHandler(t, u, route.NewState(), other, soraAccount("b", 0))

	form, contentType := multipartBody(t, map[string]string{"model": "sora-test", "prompt": "a lake"}, []byte("\x00\xff"))
	w := restCall(h, http.MethodPost, "/v1/videos", contentType, form, nil)
	req := u.only(t, "a multipart create", "b")
	var call llm.OpenAIREST
	_ = json.Unmarshal(req.Native.Body, &call)
	if w.Code != http.StatusOK || call.Raw == nil || call.Raw.ContentType != contentType || call.Raw.Data != base64.StdEncoding.EncodeToString(form) {
		t.Fatalf("multipart create: %d %s, call %+v", w.Code, w.Body, call)
	}
}

func TestOpenAIVideoCreateGoesWhereWhatItContinuesIs(t *testing.T) {
	u := newVideoHosts()
	state := route.NewState()
	h, _ := videoHostsHandler(t, u, state, soraAccount("a", 10), soraAccount("b", 0))
	onB := map[string]string{PinHeader: state.PublicID("b")}

	job := createdJob(t, h, "/v1/videos", `{"model":"sora-test","prompt":"x"}`, onB)
	file := createdJob(t, h, "/v1/files", `{}`, onB)
	u.take()
	for _, body := range []string{
		`{"model":"sora-test","prompt":"more","previous_job_id":"` + job + `"}`,
		`{"model":"sora-test","prompt":"from this","input_reference":{"file_id":"` + file + `"}}`,
	} {
		createdJob(t, h, "/v1/videos", body, nil)
		u.only(t, body, "b")
	}
	createdJob(t, h, "/v1/videos", `{"model":"sora-test","prompt":"fresh"}`, nil)
	u.only(t, "a create that continues nothing", "a")
	createdJob(t, h, "/v1/videos", `{"model":"sora-test","previous_job_id":"`+job+`"}`, map[string]string{PinHeader: state.PublicID("a")})
	u.only(t, "a create the client pinned", "a")
}

func TestVideoEditsAndExtensionsGoWhereTheirVideoIs(t *testing.T) {
	u := newVideoHosts()
	state := route.NewState()
	h, src := videoHostsHandler(t, u, state, soraAccount("a", 10), soraAccount("b", 0))
	job := createdJob(t, h, "/v1/videos", `{"model":"sora-test","prompt":"x"}`, map[string]string{PinHeader: state.PublicID("b")})
	u.take()

	for _, path := range []string{"/v1/videos/edits", "/v1/videos/extensions"} {
		next := createdJob(t, h, path, `{"prompt":"rain","video":{"id":"`+job+`"}}`, nil)
		if req := u.only(t, path, "b"); req.Model != "sora-test" || strings.Contains(string(req.Native.Body), "model") {
			t.Fatalf("%s: model %q, body %s, want the job's model and the body as it came", path, req.Model, req.Native.Body)
		}
		restCall(h, http.MethodGet, "/v1/videos/"+next, "", nil, nil)
		u.only(t, "a retrieve of what "+path+" made", "b")
		createdJob(t, h, path, `{"model":"sora-test","video":{"id":"`+next+`"}}`, nil)
		u.only(t, path+" naming a model", "b")
	}

	u.owner["video_elsewhere"] = "b"
	createdJob(t, h, "/v1/videos/edits", `{"video":{"id":"video_elsewhere"}}`, nil)
	tried, reqs := u.take()
	if len(tried) != 2 || tried[1] != "b" || reqs[1].Model != "" {
		t.Fatalf("an edit of a video core does not know tried %v, want a then b with no model", tried)
	}
	code, body, _ := postJSON(h, "/v1/videos/extensions", `{"video":{"id":"video_nowhere"}}`, nil)
	u.all(t, "an extension of a video nobody has", "a", "b")
	wantOpenAINotFound(t, "an extension of a video nobody has", code, []byte(body), "video_nowhere")
	wantNobodyHeld(t, state)

	renamed := soraAccount("c", 0)
	renamed.Models = []route.ModelEntry{{Name: "another-model"}}
	src.g.Store(videoHostsGeneration(t, u, state, renamed, soraAccount("d", 10)))
	u.owner[job] = "c"
	onC := createdJob(t, h, "/v1/videos/edits", `{"video":{"id":"`+job+`"}}`, nil)
	if tried, _ := u.take(); len(tried) != 2 || tried[1] != "c" {
		t.Fatalf("an edit after its account is gone tried %v, want d then c", tried)
	}
	createdJob(t, h, "/v1/videos/edits", `{"video":{"id":"`+onC+`"}}`, nil)
	u.only(t, "an edit of the video c made after the fallback", "c")
}

func TestVideoEditWithAModelItsAccountDoesNotList(t *testing.T) {
	u := newVideoHosts("grok")
	state := route.NewState()
	h, _ := videoHostsHandler(t, u, state, soraAccount("b", 0), videoAccount("grok", protocol.CredentialAPIKey))
	job := createdJob(t, h, "/v1/videos", `{"model":"sora-test","prompt":"x"}`, map[string]string{PinHeader: state.PublicID("b")})
	u.take()

	code, body, _ := postJSON(h, "/v1/videos/edits", `{"model":"grok-imagine-video","prompt":"rain","video":{"id":"`+job+`"}}`, nil)
	if tried, _ := u.take(); code == http.StatusOK || len(tried) != 0 {
		t.Fatalf("an edit of b's video with a model b does not list: %d %s after %v, want an error before any account", code, body, tried)
	}
	if !strings.Contains(body, `account \"`+state.PublicID("b")+`\"`) {
		t.Fatalf("the error names b as %s, want its public id %s", body, state.PublicID("b"))
	}
	restCall(h, http.MethodGet, "/v1/videos/"+job, "", nil, nil)
	u.only(t, "a poll of b's video after that edit", "b")
}

func TestVideosOfBothShapesEachKeepTheirAccount(t *testing.T) {
	u := newVideoHosts("grok")
	state := route.NewState()
	h, _ := videoHostsHandler(t, u, state, videoAccount("grok", protocol.CredentialAPIKey), soraAccount("a", 0))

	xai := createdJob(t, h, "/v1/videos/generations", `{"prompt":"x"}`, nil)
	u.only(t, "the xAI create", "grok")
	openai := createdJob(t, h, "/v1/videos", `{"model":"sora-test","prompt":"x"}`, nil)
	u.only(t, "the OpenAI-shaped create", "a")
	for _, call := range [][2]string{{http.MethodGet, "/v1/videos/" + xai + "/content"}, {http.MethodDelete, "/v1/videos/" + xai}, {http.MethodPost, "/v1/videos/" + xai + "/remix"}} {
		w := restCall(h, call[0], call[1], "", nil, nil)
		u.only(t, call[0]+" on xAI's job", "grok")
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "auth_not_found") {
			t.Fatalf("%s %s: %d %s", call[0], call[1], w.Code, w.Body)
		}
	}
	for id, maker := range map[string]string{xai: "grok", openai: "a"} {
		for range 2 {
			w := restCall(h, http.MethodGet, "/v1/videos/"+id, "", nil, nil)
			u.only(t, "a poll of "+id, maker)
			if w.Code != http.StatusOK {
				t.Fatalf("poll of %s: %d %s", id, w.Code, w.Body)
			}
		}
	}
}

func TestUnknownVideoIDTriesEveryAccount(t *testing.T) {
	for _, last := range []string{"openai", "xai"} {
		u := newVideoHosts("grok")
		state := route.NewState()
		grok := videoAccount("grok", protocol.CredentialAPIKey)
		grok.Priority = 5
		compat := 0
		if last == "xai" {
			compat = 10
		}
		h, _ := videoHostsHandler(t, u, state, grok, soraAccount("a", compat), soraAccount("b", compat))

		w := restCall(h, http.MethodGet, "/v1/videos/nowhere", "", nil, nil)
		u.all(t, "a poll of an unknown id", "a", "b", "grok")
		if last == "openai" {
			wantOpenAINotFound(t, "a poll, the OpenAI-shaped host last", w.Code, w.Body.Bytes(), "nowhere")
		} else if w.Code != http.StatusNotFound || w.Body.String() != `{"code":"not-found","error":"video nowhere not found"}` {
			t.Fatalf("a poll, xAI last: %d %s, want xAI's own body", w.Code, w.Body)
		}
		for _, call := range [][2]string{{http.MethodGet, "/v1/videos/nowhere/content"}, {http.MethodDelete, "/v1/videos/nowhere"}, {http.MethodPost, "/v1/videos/nowhere/remix"}} {
			w = restCall(h, call[0], call[1], "", nil, nil)
			u.all(t, call[1], "a", "b", "grok")
			wantOpenAINotFound(t, call[0]+" "+call[1], w.Code, w.Body.Bytes(), "nowhere")
		}
		wantNobodyHeld(t, state)
	}
}

func TestVideoRoutesThatAreNotOpenAIVideoRoutes(t *testing.T) {
	u := newVideoHosts()
	h, _ := videoHostsHandler(t, u, route.NewState(), soraAccount("a", 0))
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/v1/videos/%2E", http.StatusBadRequest},
		{http.MethodGet, "/v1/videos/a%2Fb", http.StatusBadRequest},
		{http.MethodGet, "/v1/videos/a%2Fb/content", http.StatusBadRequest},
		{http.MethodPost, "/v1/videos/characters", http.StatusMethodNotAllowed},
		{http.MethodGet, "/v1/videos/characters/char_1", http.StatusNotFound},
	} {
		if w := restCall(h, c.method, c.path, "", nil, nil); w.Code != c.want {
			t.Errorf("%s %s: got %d %s, want %d", c.method, c.path, w.Code, w.Body, c.want)
		}
	}
	if tried, _ := u.take(); len(tried) != 0 {
		t.Fatalf("requests core does not serve reached %v", tried)
	}
}

func TestVideoEditAfterItsAccountStoppedListingItsModel(t *testing.T) {
	u := newVideoHosts()
	state := route.NewState()
	h, src := videoHostsHandler(t, u, state, soraAccount("c", 0), soraAccount("d", 10))
	job := createdJob(t, h, "/v1/videos", `{"model":"sora-test","prompt":"x"}`, map[string]string{PinHeader: state.PublicID("c")})
	u.take()

	renamed := soraAccount("c", 0)
	renamed.Models = []route.ModelEntry{{Name: "another-model"}}
	src.g.Store(videoHostsGeneration(t, u, state, renamed, soraAccount("d", 10)))
	createdJob(t, h, "/v1/videos/edits", `{"prompt":"rain","video":{"id":"`+job+`"}}`, nil)
	u.only(t, "an edit naming no model of a video whose account no longer lists its model", "c")
}
