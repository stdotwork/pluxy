package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type usingUpstream struct {
	mu      sync.Mutex
	holders map[string]string
	tried   []string
}

func (u *usingUpstream) answer(account string, req llm.Request, ok []llm.Event) route.Stream {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tried = append(u.tried, account)
	names := geminigenerate.UsedResources(req.Native.Body)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(req.Native.Body, &fields)
	names = append(names, previousInteraction(fields)...)
	for _, n := range names {
		if u.holders[n] != account {
			return &events{evs: []llm.Event{{Type: llm.EventError, Error: googleNotFound(http.StatusForbidden)}}}
		}
	}
	return &events{evs: ok}
}

func (u *usingUpstream) takeTried() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	t := u.tried
	u.tried = nil
	return t
}

func usingHandler(t *testing.T, holders map[string]string) (http.Handler, *usingUpstream, heldNames) {
	t.Helper()
	return usingHandlerWith(t, route.StrategyFillFirst, holders, route.Account{ID: "g1", Extension: "pluxy/gemini"}, route.Account{ID: "g2", Extension: "pluxy/gemini"})
}

func usingHandlerWith(t *testing.T, strategy string, holders map[string]string, accounts ...route.Account) (http.Handler, *usingUpstream, heldNames) {
	t.Helper()
	up := &usingUpstream{holders: holders}
	gen := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		return up.answer(a.ID, req, hello(req))
	}
	count := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		return up.answer(a.ID, req, counted(llm.FormatGeminiGenerate, 5, `{"totalTokens":5}`)(req))
	}
	ep := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		return up.answer(a.ID, req, jsonReply(llm.FormatGeminiInteractions, `{"id":"next","status":"completed"}`))
	}
	res := newHeldNames()
	router, err := route.New(route.Config{Strategy: strategy}, accounts, gen, res.state)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ClientKeys: []string{"k"}}
	return newHandler(fixedSource{&Generation{Config: cfg, Router: router, Attempt: gen, Count: count, Endpoint: ep}}, res.store, newOpenUploads()), up, res
}

func TestGenerateGoesToTheAccountThatHoldsItsResource(t *testing.T) {
	h, up, res := usingHandler(t, map[string]string{"cachedContents/c1": "g2", "files/f1": "g2", "interactions/i1": "g2"})
	res.Remember("g2", "cachedContents/c1", "interactions/i1")
	for _, c := range []struct{ name, path, body string }{
		{"generate", "/v1beta/models/m:generateContent", `{"cachedContent":"cachedContents/c1","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{"stream", "/v1beta/models/m:streamGenerateContent?alt=sse", `{"cachedContent":"cachedContents/c1","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{"countTokens", "/v1beta/models/m:countTokens", `{"generateContentRequest":{"model":"models/m","cachedContent":"cachedContents/c1","contents":[{"parts":[{"text":"hi"}]}]}}`},
		{"interactions", "/v1beta/interactions", `{"model":"m","input":"and then?","previous_interaction_id":"i1"}`},
	} {
		if w := googleRequest(h, http.MethodPost, c.path, c.body); w.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", c.name, w.Code, w.Body)
		}
		if tried := up.takeTried(); !slices.Equal(tried, []string{"g2"}) {
			t.Errorf("%s tried %v, want only g2, which holds its resource", c.name, tried)
		}
	}

	body := `{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/f1"}}]}]}`
	if w := googleRequest(h, http.MethodPost, "/v1beta/models/m:generateContent", body); w.Code != http.StatusOK {
		t.Fatalf("unremembered file: status %d: %s", w.Code, w.Body)
	}
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g1", "g2"}) {
		t.Errorf("a file core does not know tried %v, want g1 and then g2", tried)
	}
	if res.Account("files/f1") != res.on("g2") {
		t.Errorf("after g2 served it, files/f1 is remembered on %q", res.Account("files/f1"))
	}
	googleRequest(h, http.MethodPost, "/v1beta/models/m:generateContent", strings.Replace(body, "https://generativelanguage.googleapis.com/v1beta/", "", 1))
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g2"}) {
		t.Errorf("the file by its files/ name tried %v, want only g2", tried)
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/v1beta/models/m:generateContent", strings.NewReader(`{"cachedContent":"cachedContents/c1","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	r.Header.Set("X-Goog-Api-Key", "k")
	r.Header.Set(PinHeader, "g1")
	h.ServeHTTP(w, r)
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g1"}) {
		t.Errorf("with the client's own %s, tried %v, want its account", PinHeader, tried)
	}
}

func TestGenerateNamingAResourceNoAccountHolds(t *testing.T) {
	h, up, res := usingHandler(t, map[string]string{})
	w := googleRequest(h, http.MethodPost, "/v1beta/models/m:generateContent", `{"cachedContent":"cachedContents/gone","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"PERMISSION_DENIED"`) {
		t.Errorf("status %d: %s, want Google's own 403", w.Code, w.Body)
	}
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g1", "g2"}) {
		t.Errorf("tried %v, want both accounts", tried)
	}
	if res.Account("cachedContents/gone") != "" {
		t.Errorf("a cache no account served is remembered on %q", res.Account("cachedContents/gone"))
	}
	if w := googleRequest(h, http.MethodPost, "/v1beta/models/m:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`); w.Code != http.StatusOK {
		t.Errorf("after both answered they lack the cache, a plain generate: status %d: %s", w.Code, w.Body)
	}
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g1"}) {
		t.Errorf("a plain generate tried %v, want g1 as before: a resource miss must not cool or block it", tried)
	}
}

func TestRequestNamingAResourceOnAnAccountOutOfService(t *testing.T) {
	zero := 0
	requests := []struct {
		name, path, body, resource string
		missed                     int
	}{
		{"generate", "/v1beta/models/m:generateContent", `{"cachedContent":"cachedContents/c1","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, "cachedContents/c1", http.StatusForbidden},
		{"countTokens", "/v1beta/models/m:countTokens", `{"generateContentRequest":{"model":"models/m","cachedContent":"cachedContents/c1","contents":[{"parts":[{"text":"hi"}]}]}}`, "cachedContents/c1", http.StatusOK},
		{"interactions", "/v1beta/interactions", `{"model":"m","input":"and then?","previous_interaction_id":"i1"}`, "interactions/i1", http.StatusForbidden},
	}
	for _, c := range []struct {
		name, strategy string
		outOfService   func(a *route.Account)
		keeps          bool
	}{
		{"quota-only", route.StrategyFillFirst, func(a *route.Account) { a.QuotaOnly = true }, false},
		{"weight 0", route.StrategyWeighted, func(a *route.Account) { a.Weight = &zero }, false},
		{"turned off", route.StrategyFillFirst, func(a *route.Account) { a.Held = route.HealthDisabled }, true},
		{"waiting for a sign-in", route.StrategyFillFirst, func(a *route.Account) { a.Held = route.HealthNeedsLogin }, true},
	} {
		for _, req := range requests {
			t.Run(c.name+"/"+req.name, func(t *testing.T) {
				owner := route.Account{ID: "g2", Extension: "pluxy/gemini"}
				c.outOfService(&owner)
				h, up, res := usingHandlerWith(t, c.strategy, map[string]string{req.resource: "g2"}, owner, route.Account{ID: "g3", Extension: "pluxy/gemini"})
				res.Remember("g2", req.resource)
				want := ""
				if c.keeps {
					want = "g2"
				}

				w := googleRequest(h, http.MethodPost, req.path, req.body)
				if tried := up.takeTried(); w.Code != req.missed || !slices.Equal(tried, []string{"g3"}) || res.Account(req.resource) != res.on(want) {
					t.Errorf("only g2 holds it: status %d %s after %v, held on %q; want %d after g3 answered Google's 403, and the resource held on %q", w.Code, w.Body, tried, res.Account(req.resource), req.missed, want)
				}

				up.mu.Lock()
				up.holders[req.resource] = "g3"
				up.mu.Unlock()
				w = googleRequest(h, http.MethodPost, req.path, req.body)
				if tried := up.takeTried(); w.Code != http.StatusOK || !slices.Equal(tried, []string{"g3"}) || res.Account(req.resource) != res.on("g3") {
					t.Errorf("g3 holds it too: status %d %s after %v, held on %q; want g3 to serve it and the resource held on g3", w.Code, w.Body, tried, res.Account(req.resource))
				}
			})
		}
	}
}

func TestGeminiResourceStaysOnAccountsThatServeGemini(t *testing.T) {
	const cache, interaction = "cachedContents/c1", "interactions/i1"
	uses := map[string]struct{ resource, path, body string }{
		"generate":     {cache, "/v1beta/models/m:generateContent", `{"cachedContent":"` + cache + `","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		"countTokens":  {cache, "/v1beta/models/m:countTokens", `{"generateContentRequest":{"model":"models/m","cachedContent":"` + cache + `","contents":[{"parts":[{"text":"hi"}]}]}}`},
		"interactions": {interaction, "/v1beta/interactions", `{"model":"m","input":"and then?","previous_interaction_id":"i1"}`},
	}
	for _, c := range []struct {
		name       string
		held       string
		remembered bool
	}{
		{"unknown to core", "", false},
		{"unknown to core, its account turned off", route.HealthDisabled, false},
		{"remembered, its account turned off", route.HealthDisabled, true},
		{"remembered, its account waiting for a sign-in", route.HealthNeedsLogin, true},
	} {
		for _, name := range []string{"generate", "countTokens", "interactions"} {
			use := uses[name]
			t.Run(c.name+"/"+name, func(t *testing.T) {
				gem := &geminiRESTUpstream{holders: map[string]string{cache: "g1"}}
				up := &usingUpstream{holders: map[string]string{cache: "g1", interaction: "g1"}}
				var other []string
				answer := func(ext string, a protocol.Account, req llm.Request, ok []llm.Event) route.Stream {
					if ext != "pluxy/gemini" {
						other = append(other, a.ID)
						if req.Native != nil && req.Native.Format != llm.FormatGeminiGenerate {
							return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "not served"}}}}
						}
						return &events{evs: ok}
					}
					return up.answer(a.ID, req, ok)
				}
				gen := func(_ context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
					return answer(ext, a, req, hello(req))
				}
				count := func(_ context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
					return answer(ext, a, req, counted(llm.FormatGeminiGenerate, 5, `{"totalTokens":5}`)(req))
				}
				ep := func(_ context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
					if req.Native.Format == llm.FormatGeminiInteractions {
						return answer(ext, a, req, jsonReply(llm.FormatGeminiInteractions, `{"id":"next","status":"completed"}`))
					}
					if ext != "pluxy/gemini" {
						return answer(ext, a, req, nil)
					}
					return &events{evs: gem.reply(a.ID, req)}
				}
				res := newHeldNames()
				if c.remembered {
					res.Remember("g1", use.resource)
				}
				src := &swapSource{}
				load := func(held string) {
					accounts := []route.Account{{ID: "o1", Extension: "pluxy/openai-compatible"}, {ID: "g1", Extension: "pluxy/gemini", Held: held}}
					router, err := route.New(route.Config{Strategy: route.StrategyFillFirst}, accounts, gen, res.state)
					if err != nil {
						t.Fatal(err)
					}
					src.g.Store(&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Count: count, Endpoint: ep})
				}
				load(c.held)
				h := newHandler(src, res.store, newOpenUploads())

				w := googleRequest(h, http.MethodPost, use.path, use.body)
				if c.held == "" && w.Code != http.StatusOK || c.held != "" && (w.Code == http.StatusOK || !strings.Contains(w.Body.String(), "; only an account that serves the Gemini API can use "+use.resource)) {
					t.Errorf("%s naming %s with g1 held %q: status %d: %s", name, use.resource, c.held, w.Code, w.Body)
				}
				if len(other) != 0 {
					t.Errorf("%s naming %s reached %v, an OpenAI-compatible account that cannot use it", name, use.resource, other)
				}
				want := ""
				if c.remembered || c.held == "" {
					want = res.on("g1")
				}
				if held := res.Account(use.resource); held != want {
					t.Errorf("after %s, %s is held on %q, want %q", name, use.resource, held, want)
				}

				load("")
				up.takeTried()
				if w := googleRequest(h, http.MethodPost, use.path, use.body); w.Code != http.StatusOK {
					t.Errorf("%s with g1 in service: status %d: %s", name, w.Code, w.Body)
				}
				if w := googleRequest(h, http.MethodPost, "/v1beta/cachedContents", `{"model":"models/m","contents":[{"parts":[{"text":"doc"}]}]}`); w.Code != http.StatusOK {
					t.Errorf("creating a cache for model m: status %d: %s", w.Code, w.Body)
				}
				if tried := slices.Concat(up.takeTried(), gem.takeTried()); !slices.Equal(tried, []string{"g1", "g1"}) || len(other) != 0 {
					t.Errorf("with g1 in service, %s and a cache create tried %v on Gemini and %v elsewhere; want g1 for each and nothing elsewhere", name, tried, other)
				}
				if w := googleRequest(h, http.MethodPost, "/v1beta/models/m:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`); w.Code != http.StatusOK || !slices.Equal(other, []string{"o1"}) {
					t.Errorf("a generate naming no resource: status %d, reached %v outside Gemini; want o1, first in fill-first", w.Code, other)
				}
			})
		}
	}
}

func TestGeminiResourceWithNoAccountThatServesGemini(t *testing.T) {
	var tried []string
	gen := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		tried = append(tried, a.ID)
		return &events{evs: hello(req)}
	}
	res := newHeldNames()
	router, err := route.New(route.Config{Strategy: route.StrategyFillFirst}, []route.Account{{ID: "o1", Extension: "pluxy/openai-compatible"}}, gen, res.state)
	if err != nil {
		t.Fatal(err)
	}
	h := newHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Count: gen, Endpoint: gen}}, res.store, newOpenUploads())
	const only = `only an account that serves the Gemini API can `
	for _, c := range []struct{ path, body, pin, want string }{
		{"/v1beta/models/m:generateContent", `{"cachedContent":"cachedContents/c1","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, "",
			`no account that can take this request serves model \"m\": ` + only + `use cachedContents/c1`},
		{"/v1beta/models/m:generateContent", `{"cachedContent":"cachedContents/c1","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, "o1",
			`pinned account \"` + res.state.PublicID("o1") + `\" cannot take this request: ` + only + `use cachedContents/c1`},
		{"/v1beta/models/m:countTokens", `{"contents":[{"parts":[{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/f1"}}]}]}`, "",
			`no account that can take this request serves model \"m\": ` + only + `use files/f1`},
		{"/v1beta/interactions", `{"model":"m","input":"and then?","previous_interaction_id":"i1"}`, "",
			`no account that can take this request serves model \"m\": ` + only + `use interactions/i1`},
		{"/v1beta/interactions", `{"model":"m","input":"hi"}`, "", `no account that can take this request serves model \"m\": ` + only + `serve it`},
		{"/v1beta/cachedContents", `{"model":"models/m"}`, "", `no account that can take this request serves model \"m\": ` + only + `serve it`},
		{"/v1beta/files/f1", "", "", `no account can take this request: ` + only + `serve it`},
	} {
		method := http.MethodPost
		if c.body == "" {
			method = http.MethodGet
		}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, c.path, strings.NewReader(c.body))
		r.Header.Set("X-Goog-Api-Key", "k")
		if c.pin != "" {
			r.Header.Set(PinHeader, c.pin)
		}
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"message":"`+c.want+`"`) {
			t.Errorf("%s %s (pinned %q): status %d: %s; want 404 saying %s", method, c.path, c.pin, w.Code, w.Body, c.want)
		}
	}
	if len(tried) != 0 {
		t.Errorf("Gemini API calls reached %v, an OpenAI-compatible account", tried)
	}
}
