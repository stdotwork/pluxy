package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func geminiGeneration(t *testing.T, state *route.State, up *geminiRESTUpstream, endpoint route.AttemptFunc, accounts ...route.Account) *Generation {
	t.Helper()
	return geminiGenerationWith(t, route.StrategyFillFirst, state, up, endpoint, accounts...)
}

func geminiGenerationWith(t *testing.T, strategy string, state *route.State, up *geminiRESTUpstream, endpoint route.AttemptFunc, accounts ...route.Account) *Generation {
	t.Helper()
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("a resource request went to generate")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	if endpoint == nil {
		endpoint = func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
			return &events{evs: up.reply(a.ID, req)}
		}
	}
	router, err := route.New(route.Config{Strategy: strategy}, accounts, gen, state)
	if err != nil {
		t.Fatal(err)
	}
	return &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Endpoint: endpoint}
}

func TestGeminiNamesAndOpenAIIDsShareOneStore(t *testing.T) {
	gem := &geminiRESTUpstream{holders: map[string]string{"files/g-file": "g2"}}
	oai := newRESTUpstream(map[string]string{"o1": "team-1", "o2": "team-2"})
	ep := func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		if ext == "pluxy/gemini" {
			return &events{evs: gem.reply(a.ID, req)}
		}
		return oai.endpoint(ctx, ext, a, req)
	}
	held := newHeldNames()
	g := geminiGeneration(t, held.state, gem, ep,
		route.Account{ID: "g1", Extension: "pluxy/gemini"}, route.Account{ID: "g2", Extension: "pluxy/gemini"},
		route.Account{ID: "o1", Extension: "pluxy/openai-compatible"}, route.Account{ID: "o2", Extension: "pluxy/openai-compatible"})
	h := newHandler(fixedSource{g}, held.store, newOpenUploads())
	openAIRequest := func(method, path, body, pin string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer k")
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if pin != "" {
			r.Header.Set(PinHeader, pin)
		}
		h.ServeHTTP(w, r)
		return w
	}

	w := openAIRequest(http.MethodPost, "/v1/files", `{"purpose":"batch"}`, "o2")
	var file struct {
		ID string `json:"id"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &file) != nil || file.ID == "" {
		t.Fatalf("OpenAI upload: status %d: %s", w.Code, w.Body)
	}
	if w := googleRequest(h, http.MethodGet, "/v1beta/files/g-file", ""); w.Code != http.StatusOK {
		t.Fatalf("Gemini file search: status %d: %s", w.Code, w.Body)
	}
	if tried := gem.takeTried(); !slices.Equal(tried, []string{"g1", "g2"}) {
		t.Errorf("an unknown Gemini file tried %v, want g1 and then g2", tried)
	}
	oai.take()

	if w := googleRequest(h, http.MethodGet, "/v1/files/g-file", ""); w.Code != http.StatusOK {
		t.Errorf("a Google client's GET /v1/files/g-file: status %d: %s", w.Code, w.Body)
	}
	if tried := gem.takeTried(); !slices.Equal(tried, []string{"g2"}) {
		t.Errorf("a remembered Gemini file tried %v, want only g2", tried)
	}
	if w := openAIRequest(http.MethodGet, "/v1/files/"+file.ID, "", ""); w.Code != http.StatusOK {
		t.Errorf("an OpenAI client's GET /v1/files/%s: status %d: %s", file.ID, w.Code, w.Body)
	}
	if tried, _ := oai.take(); !slices.Equal(tried, []string{"o2"}) {
		t.Errorf("a remembered OpenAI file tried %v, want only o2", tried)
	}
	if tried := gem.takeTried(); len(tried) != 0 {
		t.Errorf("an OpenAI file call reached the Gemini accounts %v", tried)
	}
	if owner, ok := soleOwner(held.store, []binding{{kind: kindFile, id: file.ID}}); !ok || owner.Account != held.on("o2") || held.Account("files/g-file") != held.on("g2") {
		t.Errorf("the store holds the OpenAI file on %q (%v) and the Gemini file on %q; want o2 and g2", owner.Account, ok, held.Account("files/g-file"))
	}
}

func TestGeminiResourceWhoseAccountIsGoneOrHeld(t *testing.T) {
	gem := &geminiRESTUpstream{holders: map[string]string{"cachedContents/c1": "g2"}}
	held := newHeldNames()
	held.Remember("g2", "cachedContents/c1")
	src := &swapSource{}
	g1, g3 := route.Account{ID: "g1", Extension: "pluxy/gemini"}, route.Account{ID: "g3", Extension: "pluxy/gemini"}
	src.g.Store(geminiGeneration(t, held.state, gem, nil, g1, g3))
	h := newHandler(src, held.store, newOpenUploads())

	gem.holders["cachedContents/c1"] = "g3"
	if w := googleRequest(h, http.MethodGet, "/v1beta/cachedContents/c1", ""); w.Code != http.StatusOK {
		t.Fatalf("a cache whose account is gone: status %d: %s", w.Code, w.Body)
	}
	if tried := gem.takeTried(); !slices.Equal(tried, []string{"g1", "g3"}) || held.Account("cachedContents/c1") != held.on("g3") {
		t.Errorf("a cache whose account is gone tried %v and is now held on %q; want g1, g3 and g3", tried, held.Account("cachedContents/c1"))
	}

	g3.Held = route.HealthDisabled
	src.g.Store(geminiGeneration(t, held.state, gem, nil, g1, g3))
	w := googleRequest(h, http.MethodGet, "/v1beta/cachedContents/c1", "")
	if tried := gem.takeTried(); len(tried) != 0 || w.Code == http.StatusOK || held.Account("cachedContents/c1") != held.on("g3") {
		t.Errorf("with g3 turned off: status %d %s after %v, held on %q; want an error, no call, and the cache kept on g3", w.Code, w.Body, tried, held.Account("cachedContents/c1"))
	}

	g3.Held = ""
	src.g.Store(geminiGeneration(t, held.state, gem, nil, g1, g3))
	if w := googleRequest(h, http.MethodGet, "/v1beta/cachedContents/c1", ""); w.Code != http.StatusOK {
		t.Errorf("g3 back in service: status %d: %s", w.Code, w.Body)
	}
	if tried := gem.takeTried(); !slices.Equal(tried, []string{"g3"}) {
		t.Errorf("g3 back in service tried %v, want only g3", tried)
	}
}

func TestInteractionsContinuationRemembersItsPreviousInteraction(t *testing.T) {
	h, up, res := usingHandler(t, map[string]string{"interactions/i2": "g2"})
	body := `{"model":"m","input":"and then?","previous_interaction_id":"i2"}`
	if w := googleRequest(h, http.MethodPost, "/v1beta/interactions", body); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g1", "g2"}) || res.Account("interactions/i2") != res.on("g2") {
		t.Errorf("an unknown previous interaction tried %v and is held on %q; want g1, g2 and g2", tried, res.Account("interactions/i2"))
	}
	googleRequest(h, http.MethodPost, "/v1beta/interactions", body)
	if tried := up.takeTried(); !slices.Equal(tried, []string{"g2"}) {
		t.Errorf("the next continuation tried %v, want only g2", tried)
	}
}

func TestResourceOnAnAccountRoutingLeavesOut(t *testing.T) {
	zero := 0
	for _, c := range []struct {
		name, strategy string
		leaveOut       func(a *route.Account)
	}{
		{"quota-only", route.StrategyFillFirst, func(a *route.Account) { a.QuotaOnly = true }},
		{"weight 0", route.StrategyWeighted, func(a *route.Account) { a.Weight = &zero }},
	} {
		t.Run(c.name, func(t *testing.T) {
			gem := &geminiRESTUpstream{holders: map[string]string{"cachedContents/c1": "g3"}}
			oai := newRESTUpstream(map[string]string{"o2": "team", "o3": "team"})
			oai.owner["file-1"] = "team"
			ep := func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
				if ext == "pluxy/gemini" {
					return &events{evs: gem.reply(a.ID, req)}
				}
				return oai.endpoint(ctx, ext, a, req)
			}
			g2, o2 := route.Account{ID: "g2", Extension: "pluxy/gemini"}, route.Account{ID: "o2", Extension: "pluxy/openai-compatible"}
			c.leaveOut(&g2)
			c.leaveOut(&o2)
			held := newHeldNames()
			held.Remember("g2", "cachedContents/c1")
			held.RememberMade("o2", []binding{{kind: kindFile, id: "file-1"}})
			g := geminiGenerationWith(t, c.strategy, held.state, gem, ep,
				g2, route.Account{ID: "g3", Extension: "pluxy/gemini"}, o2, route.Account{ID: "o3", Extension: "pluxy/openai-compatible"})
			h := newHandler(fixedSource{g}, held.store, newOpenUploads())

			if w := googleRequest(h, http.MethodGet, "/v1beta/cachedContents/c1", ""); w.Code != http.StatusOK {
				t.Errorf("a cache on a %s account: status %d: %s", c.name, w.Code, w.Body)
			}
			if tried := gem.takeTried(); !slices.Equal(tried, []string{"g3"}) || held.Account("cachedContents/c1") != held.on("g3") {
				t.Errorf("a cache on a %s account tried %v and is held on %q; want g3 and g3", c.name, tried, held.Account("cachedContents/c1"))
			}

			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/v1/files/file-1", nil)
			r.Header.Set("Authorization", "Bearer k")
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Errorf("an OpenAI file on a %s account: status %d: %s", c.name, w.Code, w.Body)
			}
			owner, _ := soleOwner(held.store, []binding{{kind: kindFile, id: "file-1"}})
			if tried, _ := oai.take(); !slices.Equal(tried, []string{"o3"}) || owner.Account != held.on("o3") {
				t.Errorf("an OpenAI file on a %s account tried %v and is held on %q; want o3 and o3", c.name, tried, owner.Account)
			}
		})
	}
}

func TestStreamedInteractionRemembersItsID(t *testing.T) {
	gem := &geminiRESTUpstream{holders: map[string]string{}}
	ep := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		if req.Native.Format != llm.FormatGeminiInteractions {
			return &events{evs: gem.reply(a.ID, req)}
		}
		gem.mu.Lock()
		gem.holders["interactions/s1"] = a.ID
		gem.mu.Unlock()
		evs := bodyReply("text/event-stream",
			"event: interaction.start\ndata: {\"event_type\":\"interaction.start\",\"interaction\":{\"id\":\"s1\",\"status\":\"in_progress\"}}\n\n",
			"event: interaction.complete\ndata: {\"event_type\":\"interaction.complete\",\"interaction\":{\"id\":\"s1\",\"status\":\"completed\"}}\n\n")
		evs[0].Response.Format = llm.FormatGeminiInteractions
		return &events{evs: evs}
	}
	held := newHeldNames()
	g := geminiGeneration(t, held.state, gem, ep, route.Account{ID: "g1", Extension: "pluxy/gemini"}, route.Account{ID: "g2", Extension: "pluxy/gemini"})
	h := newHandler(fixedSource{g}, held.store, newOpenUploads())

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(`{"model":"m","input":"hi","stream":true}`))
	r.Header.Set("X-Goog-Api-Key", "k")
	r.Header.Set(PinHeader, "g2")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "event: interaction.start") {
		t.Fatalf("streamed create: status %d: %s", w.Code, w.Body)
	}
	if held.Account("interactions/s1") != held.on("g2") {
		t.Errorf("the streamed interaction is held on %q, want g2", held.Account("interactions/s1"))
	}
	if w := googleRequest(h, http.MethodGet, "/v1beta/interactions/s1", ""); w.Code != http.StatusOK {
		t.Fatalf("GET the streamed interaction: status %d: %s", w.Code, w.Body)
	}
	if tried := gem.takeTried(); !slices.Equal(tried, []string{"g2"}) {
		t.Errorf("GET the streamed interaction tried %v, want only g2", tried)
	}
}
