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

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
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
