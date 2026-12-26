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
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/resources"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type geminiRESTUpstream struct {
	mu      sync.Mutex
	holders map[string]string
	tried   []string
	calls   []llm.Request
	made    int
	pad     int
	timeout string
}

func googleNotFound(status int) *llm.Error {
	name := map[int]string{403: "PERMISSION_DENIED", 404: "NOT_FOUND"}[status]
	raw := fmt.Sprintf(`{"error":{"code":%d,"message":"Requested entity was not found.","status":%q}}`, status, name)
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Status: status,
		ProviderCode: name, Message: "Requested entity was not found.", Raw: json.RawMessage(raw)}
}

func jsonReply(format, body string) []llm.Event {
	raw, _ := json.Marshal(llm.EndpointReply{ContentType: "application/json"})
	b, _ := json.Marshal(body)
	return []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: format, Raw: raw}},
		{Type: llm.EventNative, Raw: b},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}
}

func (u *geminiRESTUpstream) reply(account string, req llm.Request) []llm.Event {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tried = append(u.tried, account)
	u.calls = append(u.calls, req)
	if account == u.timeout {
		return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint, Retryable: true, Message: "timed out"}}}
	}
	if req.Native.Format == llm.FormatGeminiInteractions {
		u.made++
		id := fmt.Sprintf("i%d", u.made)
		u.holders["interactions/"+id] = account
		return jsonReply(req.Native.Format, `{"id":"`+id+`","status":"in_progress"}`)
	}
	if req.Native.Format != llm.FormatGeminiREST {
		return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "not served"}}}
	}
	var rc llm.GeminiREST
	if err := json.Unmarshal(req.Native.Body, &rc); err != nil {
		return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInvalidRequest, Message: err.Error()}}}
	}
	switch {
	case rc.Method == http.MethodPost && (rc.Path == "cachedContents" || strings.HasSuffix(rc.Path, ":batchGenerateContent")):
		u.made++
		name := fmt.Sprintf("cachedContents/c%d", u.made)
		if rc.Path != "cachedContents" {
			name = fmt.Sprintf("batches/b%d", u.made)
		}
		u.holders[name] = account
		return jsonReply(llm.FormatGeminiREST, `{"name":"`+name+`"}`)
	case !strings.Contains(rc.Path, "/"):
		var items []string
		for name, holder := range u.holders {
			if holder == account && strings.HasPrefix(name, rc.Path+"/") {
				items = append(items, `{"name":"`+name+`"}`)
			}
		}
		slices.Sort(items)
		return jsonReply(llm.FormatGeminiREST, `{"`+rc.Path+`":[`+strings.Join(items, ",")+`]}`)
	}
	name := resourceName(rc.Path)
	if u.holders[name] != account {
		return []llm.Event{{Type: llm.EventError, Error: googleNotFound(http.StatusNotFound)}}
	}
	if rc.Method == http.MethodDelete {
		delete(u.holders, name)
		return jsonReply(llm.FormatGeminiREST, `{}`)
	}
	if u.pad > 0 {
		return jsonReply(llm.FormatGeminiREST, `{"name":"`+name+`","pad":"`+strings.Repeat("x", u.pad)+`"}`)
	}
	return jsonReply(llm.FormatGeminiREST, `{"name":"`+name+`"}`)
}

func (u *geminiRESTUpstream) takeTried() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	t := u.tried
	u.tried = nil
	return t
}

type heldNames struct {
	store *resources.Store
	state *route.State
}

func newHeldNames() heldNames {
	return heldNames{store: resources.New(resources.DefaultMax, resourceLifetimes), state: route.NewState()}
}

func (h heldNames) on(account string) string {
	if account == "" {
		return ""
	}
	return h.state.PublicID(account)
}

func (h heldNames) Account(name string) string {
	owner, _ := soleOwner(h.store, []binding{geminiBinding(name, time.Time{})})
	return owner.Account
}

func (h heldNames) Remember(account string, names ...string) {
	for _, name := range names {
		bindAll(h.store, []binding{geminiBinding(name, time.Time{})}, resources.Owner{Account: h.on(account)})
	}
}

func (h heldNames) RememberMade(account string, made []binding) {
	bindAll(h.store, made, resources.Owner{Account: h.on(account)})
}

func restHandler(t *testing.T, holders map[string]string) (http.Handler, *geminiRESTUpstream, heldNames) {
	t.Helper()
	if holders == nil {
		holders = map[string]string{}
	}
	up := &geminiRESTUpstream{holders: holders}
	accounts := []route.Account{{ID: "g1", Extension: "pluxy/gemini", Kind: protocol.CredentialOAuth}, {ID: "c1", Extension: "pluxy/claude"}, {ID: "g2", Extension: "pluxy/gemini", Kind: protocol.CredentialOAuth}}
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("a resource request went to generate")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	ep := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		return &events{evs: up.reply(a.ID, req)}
	}
	res := newHeldNames()
	router, err := route.New(route.Config{Strategy: "fill-first"}, accounts, gen, res.state)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ClientKeys: []string{"k"}}
	return newHandler(fixedSource{&Generation{Config: cfg, Router: router, Attempt: gen, Endpoint: ep}}, res.store, newOpenUploads()), up, res
}

func googleRequest(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Goog-Api-Key", "k")
	h.ServeHTTP(w, r)
	return w
}

func TestGeminiRESTEnvelope(t *testing.T) {
	h, up, _ := restHandler(t, map[string]string{"cachedContents/abc": "g1"})
	w := googleRequest(h, http.MethodPatch, "/v1beta/cachedContents/abc?updateMask=ttl&key=k", `{"ttl":"60s"}`)
	if w.Code != http.StatusOK || w.Body.String() != `{"name":"cachedContents/abc"}` {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	got := up.calls[0]
	if got.Model != "" || got.Native.Format != llm.FormatGeminiREST {
		t.Fatalf("call = %+v, want a gemini.rest call with no model", got)
	}
	want := `{"method":"PATCH","version":"v1beta","path":"cachedContents/abc","query":{"updateMask":"ttl"},"body":{"ttl":"60s"}}`
	if string(got.Native.Body) != want {
		t.Errorf("envelope = %s\nwant       %s", got.Native.Body, want)
	}

	w = googleRequest(h, http.MethodPost, "/v1/models/m1:batchGenerateContent", `{"batch":{"model":"models/m1"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("batch: status %d: %s", w.Code, w.Body)
	}
	last := up.calls[len(up.calls)-1]
	if last.Model != "m1" || !strings.Contains(string(last.Native.Body), `"version":"v1","path":"models/m1:batchGenerateContent"`) {
		t.Errorf("batch call = model %q, %s; want model m1 and the path with its version", last.Model, last.Native.Body)
	}

	w = googleRequest(h, http.MethodPost, "/v1beta/cachedContents", "not json")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"INVALID_ARGUMENT"`) {
		t.Errorf("a body that is not JSON: status %d: %s, want Google's 400", w.Code, w.Body)
	}
	w = googleRequest(h, http.MethodPost, "/v1beta/batches/b1:pause", "")
	if w.Code != http.StatusNotFound || len(up.calls) != 2 {
		t.Errorf("POST batches/b1:pause: status %d, %d calls; want 404 and no call", w.Code, len(up.calls))
	}
}

func TestGeminiRESTFindsAndRemembersTheAccount(t *testing.T) {
	h, up, res := restHandler(t, map[string]string{"files/f1": "g2"})
	w := googleRequest(h, http.MethodGet, "/v1beta/files/f1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g1", "g2"}) {
		t.Fatalf("tried %v, want each Gemini account in turn and no other", tried)
	}
	if res.Account("files/f1") != res.on("g2") {
		t.Errorf("remembered %q for files/f1, want g2", res.Account("files/f1"))
	}
	googleRequest(h, http.MethodGet, "/v1beta/files/f1", "")
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g2"}) {
		t.Errorf("second call tried %v, want only the account that holds it", tried)
	}

	w = googleRequest(h, http.MethodDelete, "/v1beta/files/f1", "")
	if w.Code != http.StatusOK || res.Account("files/f1") != "" {
		t.Errorf("DELETE: status %d, still remembered as %q", w.Code, res.Account("files/f1"))
	}
	up.takeTried()

	w = googleRequest(h, http.MethodPost, "/v1beta/cachedContents", `{"model":"models/m1","contents":[]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status %d: %s", w.Code, w.Body)
	}
	if last := up.calls[len(up.calls)-1]; last.Model != "m1" {
		t.Errorf("create routed by model %q, want m1", last.Model)
	}
	var made struct{ Name string }
	_ = json.Unmarshal(w.Body.Bytes(), &made)
	holder := up.holders[made.Name]
	if res.Account(made.Name) != res.on(holder) || holder == "" {
		t.Errorf("created %s on %q, remembered %q", made.Name, holder, res.Account(made.Name))
	}
	up.takeTried()
	googleRequest(h, http.MethodGet, "/v1beta/"+made.Name, "")
	if tried := up.takeTried(); !slices.Equal(tried, []string{holder}) {
		t.Errorf("GET of the new cache tried %v, want %s alone", tried, holder)
	}
}

func TestGeminiRESTCreateIsNotSentToASecondAccountAfterATimeout(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body string
		wantTried                []string
		wantOK                   bool
	}{
		{"create", http.MethodPost, "/v1beta/cachedContents", `{"model":"models/m1","contents":[]}`, []string{"g1"}, false},
		{"retrieve", http.MethodGet, "/v1beta/files/f1", "", []string{"g1", "g2"}, true},
		{"background interaction", http.MethodPost, "/v1beta/interactions", `{"model":"m1","input":"hi","background":true}`, []string{"g1"}, false},
		{"interaction in the foreground", http.MethodPost, "/v1beta/interactions", `{"model":"m1","input":"hi"}`, []string{"g1", "g2"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, up, _ := restHandler(t, map[string]string{"files/f1": "g2"})
			up.timeout = "g1"
			w := googleRequest(h, tc.method, tc.path, tc.body)
			if tried := up.takeTried(); !slices.Equal(tried, tc.wantTried) || (w.Code == http.StatusOK) != tc.wantOK {
				t.Fatalf("%d %s after %v, want ok=%v after %v", w.Code, w.Body, tried, tc.wantOK, tc.wantTried)
			}
		})
	}
}

func TestGeminiRESTRemembersTheAccountOfALongReply(t *testing.T) {
	t.Parallel()
	h, up, res := restHandler(t, map[string]string{"files/f1": "g2"})
	up.pad = maxBoundReplyBytes
	if w := googleRequest(h, http.MethodGet, "/v1beta/files/f1", ""); w.Code != http.StatusOK || w.Body.Len() <= maxBoundReplyBytes {
		t.Fatalf("status %d, %d bytes", w.Code, w.Body.Len())
	}
	up.takeTried()
	if res.Account("files/f1") != res.on("g2") {
		t.Errorf("remembered %q for files/f1 after a reply over %d bytes, want g2", res.Account("files/f1"), maxBoundReplyBytes)
	}
	googleRequest(h, http.MethodGet, "/v1beta/files/f1", "")
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g2"}) {
		t.Errorf("second call tried %v, want only the account that holds it", tried)
	}
}

func TestGeminiRESTListsLearnTheirItems(t *testing.T) {
	h, up, res := restHandler(t, map[string]string{"batches/b7": "g2"})
	up.mu.Lock()
	up.holders["batches/b8"] = "g1"
	up.mu.Unlock()
	w := googleRequest(h, http.MethodGet, "/v1beta/batches", "")
	if w.Code != http.StatusOK || w.Body.String() != `{"batches":[{"name":"batches/b8"}]}` {
		t.Fatalf("list: status %d: %s, want the first account's items only", w.Code, w.Body)
	}
	if res.Account("batches/b8") != res.on("g1") || res.Account("batches/b7") != "" {
		t.Errorf("remembered b8 on %q and b7 on %q", res.Account("batches/b8"), res.Account("batches/b7"))
	}
}

func TestGeminiRESTNoAccountHoldsIt(t *testing.T) {
	h, up, _ := restHandler(t, nil)
	w := googleRequest(h, http.MethodGet, "/v1beta/cachedContents/gone", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status %d: %s, want Google's 404", w.Code, w.Body)
	}
	var g struct {
		Error struct {
			Code    int
			Status  string
			Message string
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil || g.Error.Code != 404 || g.Error.Status != "NOT_FOUND" || g.Error.Message != "Requested entity was not found." {
		t.Errorf("body = %s, want Google's NOT_FOUND error", w.Body)
	}
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g1", "g2"}) {
		t.Errorf("tried %v, want both Gemini accounts", tried)
	}
}

func TestGeminiRESTV1IsGoogleOnly(t *testing.T) {
	h, up, _ := restHandler(t, nil)
	calls := func(format string) int {
		n := 0
		for _, c := range up.calls {
			if c.Native.Format == format {
				n++
			}
		}
		return n
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/cachedContents", nil)
	r.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound || len(up.calls) != 0 {
		t.Errorf("an OpenAI client's GET /v1/cachedContents: status %d, %d calls; want 404 and none", w.Code, len(up.calls))
	}
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/v1/cachedContents", nil)
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("GET /v1/cachedContents with no key: status %d, want 404 as for any unknown route", w.Code)
	}
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/v1/files", nil)
	r.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(w, r)
	if calls(llm.FormatGeminiREST) != 0 || calls(llm.FormatOpenAIREST) == 0 {
		t.Errorf("an OpenAI client's GET /v1/files made %d gemini.rest and %d openai.rest calls; want it served as openai.rest", calls(llm.FormatGeminiREST), calls(llm.FormatOpenAIREST))
	}
	if w := googleRequest(h, http.MethodGet, "/v1/files", ""); w.Code != http.StatusOK || calls(llm.FormatGeminiREST) != 1 {
		t.Errorf("a Google client's GET /v1/files: status %d: %s", w.Code, w.Body)
	}
}

func TestInteractionsCreateRemembersItsAccount(t *testing.T) {
	h, up, res := restHandler(t, nil)
	w := googleRequest(h, http.MethodPost, "/v1beta/interactions", `{"model":"m1","input":"hi","background":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create: status %d: %s", w.Code, w.Body)
	}
	maker := up.holders["interactions/i1"]
	if maker == "" || res.Account("interactions/i1") != res.on(maker) {
		t.Fatalf("made on %q, remembered %q", maker, res.Account("interactions/i1"))
	}
	up.takeTried()
	if w := googleRequest(h, http.MethodGet, "/v1beta/interactions/i1", ""); w.Code != http.StatusOK {
		t.Fatalf("GET: status %d: %s", w.Code, w.Body)
	}
	if tried := up.takeTried(); !slices.Equal(tried, []string{maker}) {
		t.Errorf("GET tried %v, want %s alone", tried, maker)
	}
}

func TestResourcesLastUntilTheUpstreamExpiry(t *testing.T) {
	soon := time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	gone := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	made := madeResources([]byte(`{"cachedContents":[
		{"name":"cachedContents/live","expireTime":"` + soon + `"},
		{"name":"cachedContents/over","expireTime":"` + gone + `"}],
		"file":{"name":"files/f1","expirationTime":"` + gone + `"}}`))
	res := newHeldNames()
	res.RememberMade("a", made)
	res.Remember("a", "batches/b1")
	for name, want := range map[string]string{"cachedContents/live": "a", "cachedContents/over": "", "files/f1": "", "batches/b1": "a"} {
		if got := res.Account(name); got != res.on(want) {
			t.Errorf("%s held on %q, want %q", name, got, want)
		}
	}
}

func TestResourceName(t *testing.T) {
	for path, want := range map[string]string{
		"cachedContents/abc":            "cachedContents/abc",
		"batches/b1:cancel":             "batches/b1",
		"interactions/i1/cancel":        "interactions/i1",
		"operations/x/y":                "operations/x/y",
		"files":                         "",
		"models/m:batchGenerateContent": "",
	} {
		if got := resourceName(path); got != want {
			t.Errorf("resourceName(%q) = %q, want %q", path, got, want)
		}
	}
}
