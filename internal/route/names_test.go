package route

import (
	"cmp"
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestModelEntryJSON(t *testing.T) {
	var got []ModelEntry
	if err := json.Unmarshal([]byte(`["a", {"name": "b", "alias": "c"}, {"name": "d"}]`), &got); err != nil {
		t.Fatal(err)
	}
	if want := []ModelEntry{{Name: "a"}, {Name: "b", Alias: "c"}, {Name: "d"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	b, _ := json.Marshal(got)
	if string(b) != `["a",{"name":"b","alias":"c"},"d"]` {
		t.Errorf("marshalled %s", b)
	}
	forced := `[{"name":"a","force_mapping":true},{"name":"b","alias":"c","force_mapping":true}]`
	if err := json.Unmarshal([]byte(forced), &got); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(got); string(b) != forced {
		t.Errorf("marshalled %s, want %s", b, forced)
	}
	if err := json.Unmarshal([]byte(`[{"name": "b", "aliases": "c"}]`), &got); err == nil {
		t.Error("an unknown field in a model entry was accepted")
	}
}

func TestResolveConfigModels(t *testing.T) {
	a := &Account{ID: "a", Models: []ModelEntry{{Name: "up-a", Alias: "pub-a"}, {Name: "up-b"}, {Name: "Up-C"}, {Name: "up-d", Alias: "pub-d"}},
		ExcludedModels: []string{"up-d", "*-c"}}
	for model, want := range map[string]string{"pub-a": "up-a", "PUB-A": "up-a", "up-b": "up-b", "UP-B": "up-b", "pub-d": "up-d"} {
		if n, ok := a.resolve(model, "", false, nil); !ok || n.Upstream != want {
			t.Errorf("resolve(%q) = %q, %v; want %q", model, n.Upstream, ok, want)
		}
	}
	for _, model := range []string{"up-a", "UP-A", "Up-C", "up-c", "nope"} {
		if n, ok := a.resolve(model, "", false, nil); ok {
			t.Errorf("resolve(%q) = %q; want not served", model, n.Upstream)
		}
	}
}

func TestResolveAnyModel(t *testing.T) {
	a := &Account{ID: "a", ExcludedModels: []string{"gpt-6.1-sol", "astra", "*mini*"},
		ModelAlias: []ModelAlias{{Name: "gpt-6.1-sol", Alias: "sol"}, {Name: "GPT-6-ASTRA", Alias: "astra", Fork: true}, {Name: "gpt-6-luna", Alias: "luna"}}}
	for model, want := range map[string]string{"astra": "GPT-6-ASTRA", "ASTRA": "GPT-6-ASTRA", "gpt-6-astra": "gpt-6-astra", "luna": "gpt-6-luna", "LUNA": "gpt-6-luna", "anything": "anything", "Anything": "Anything"} {
		if n, ok := a.resolve(model, "", false, nil); !ok || n.Upstream != want {
			t.Errorf("resolve(%q) = %q, %v; want %q", model, n.Upstream, ok, want)
		}
	}
	for _, model := range []string{"sol", "SOL", "gpt-6.1-sol", "GPT-6.1-Sol", "gpt-6-luna", "GPT-6-Luna", "gpt-5-MINI-x"} {
		if n, ok := a.resolve(model, "", false, nil); ok {
			t.Errorf("resolve(%q) = %q; want not served", model, n.Upstream)
		}
	}
}

func TestResolvePrefix(t *testing.T) {
	a := &Account{ID: "a", Prefix: "team", Models: []ModelEntry{{Name: "up-a", Alias: "pub-a"}, {Name: "team"}}}
	cases := []struct {
		model string
		force bool
		want  string
	}{
		{"team/pub-a", false, "up-a"}, {"pub-a", false, "up-a"}, {"Team/PUB-A", false, "up-a"}, {"teams/pub-a", false, ""},
		{"team/pub-a", true, "up-a"}, {"pub-a", true, ""},
		{"team", true, "team"}, {"TEAM", true, "team"}, {"team/team", true, "team"}, {"Team/pub-a", true, "up-a"},
	}
	for _, c := range cases {
		n, ok := a.resolve(c.model, "", c.force, nil)
		got := n.Upstream
		if (c.want == "") == ok || got != c.want {
			t.Errorf("resolve(%q, force %v) = %q, %v; want %q", c.model, c.force, got, ok, c.want)
		}
	}
	b := &Account{ID: "b"}
	if n, ok := b.resolve("team/pub-a", "", true, nil); !ok || n.Upstream != "team/pub-a" {
		t.Errorf("resolve on an account without a prefix = %q, %v", n.Upstream, ok)
	}
}

func TestResolveReplyModel(t *testing.T) {
	models := &Account{ID: "m", Prefix: "team", Models: []ModelEntry{
		{Name: "up-a", Alias: "pub-a", ForceMapping: true}, {Name: "up-b", ForceMapping: true}, {Name: "up-c", Alias: "pub-c"},
		{Name: "up-d", Alias: "mid", ForceMapping: true},
	}, ModelAlias: []ModelAlias{{Name: "mid", Alias: "outer", Fork: true}}}
	rules := &Account{ID: "r", Prefix: "team", ModelAlias: []ModelAlias{
		{Name: "up-x", Alias: "X", Fork: true, ForceMapping: true}, {Name: "up-y", Alias: "y"},
	}}
	cases := []struct {
		a               *Account
		catalog         []string
		model           string
		upstream, reply string
	}{
		{models, nil, "pub-a", "up-a", "pub-a"},
		{models, nil, "team/pub-a", "up-a", "pub-a"},
		{models, nil, "up-b", "up-b", "up-b"},
		{models, nil, "pub-c", "up-c", ""},
		{models, nil, "mid", "up-d", "mid"},
		{models, nil, "outer", "up-d", ""},
		{rules, []string{"up-x", "up-y", "plain"}, "X", "up-x", "X"},
		{rules, []string{"up-x", "up-y", "plain"}, "team/X", "up-x", "X"},
		{rules, []string{"up-x", "up-y", "plain"}, "up-x", "up-x", ""},
		{rules, []string{"up-x", "up-y", "plain"}, "y", "up-y", ""},
		{rules, []string{"up-x", "up-y", "plain"}, "plain", "plain", ""},
		{rules, nil, "team/X", "up-x", "X"},
		{rules, nil, "up-x", "up-x", ""},
		{rules, nil, "anything", "anything", ""},
	}
	for _, c := range cases {
		n, ok := c.a.resolve(c.model, "", false, c.catalog)
		upstream, reply := n.Upstream, n.reply()
		if !ok || upstream != c.upstream || reply != c.reply {
			t.Errorf("account %s, list %v, resolve(%q) = %q, reply %q, %v; want %q, reply %q", c.a.ID, c.catalog, c.model, upstream, reply, ok, c.upstream, c.reply)
		}
	}
}

func TestEachAttemptCarriesItsOwnReplyModel(t *testing.T) {
	h := newHarness(t, Config{Chains: map[string][]Step{"best": {{Model: "first"}, {Model: "second"}, {Model: "up-c"}}}},
		Account{ID: "a", Models: []ModelEntry{{Name: "up-a", Alias: "first", ForceMapping: true}}},
		Account{ID: "b", Models: []ModelEntry{{Name: "up-b", Alias: "second", ForceMapping: true}}},
		Account{ID: "c", Models: []ModelEntry{{Name: "up-c"}}},
	)
	down := script{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Retryable: true, Scope: llm.ScopeModel, RetryAfterMS: 60000}}}
	h.on("a", down)
	h.on("b", ok(), down)
	var carried []string
	ask := func() {
		req := h.req("best")
		req.Attempting = func(a Attempt) { carried = append(carried, a.Account+"="+a.ReplyModel) }
		h.run(req)
	}
	ask()
	ask()
	if want := []string{"a=first", "b=second", "b=second", "c="}; !slices.Equal(carried, want) {
		t.Errorf("attempts carried %q, want %q", carried, want)
	}
}

func TestReplyRenamed(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"model":"up","x":1}`, `{"model":"a","x":1}`},
		{` { "modelVersion" : "up" , "id":"up"} `, ` { "modelVersion" : "a" , "id":"up"} `},
		{`{"type":"response.completed","response":{"id":"r","model":"up","modelVersion":"up","output":[{"model":"keep"}]}}`,
			`{"type":"response.completed","response":{"id":"r","model":"a","modelVersion":"a","output":[{"model":"keep"}]}}`},
		{`{"message": {"content":"\"model\":\"up\" é\\","model":"up","modelVersion":"keep"},"model":null}`,
			`{"message": {"content":"\"model\":\"up\" é\\","model":"a","modelVersion":"keep"},"model":"a"}`},
		{`{"mod\u0065l":"u\u0070"}`, `{"mod\u0065l":"a"}`},
		{`{"delta":{"model":"keep"},"message":"model","response":null}`, ""},
		{`[{"model":"keep"}]`, ""},
		{`"model"`, ""},
		{`{"model":"up"`, ""},
		{`{"model":"up"} {"model":"up"}`, ""},
		{`[DONE]`, ""},
		{"", ""},
	} {
		want := cmp.Or(c.want, c.in)
		if got := ReplyRenamed(json.RawMessage(c.in), "a"); string(got) != want {
			t.Errorf("ReplyRenamed(%s) = %s, want %s", c.in, got, want)
		}
	}
}

func publics(ns []Name) []string {
	var out []string
	for _, n := range ns {
		out = append(out, n.Public)
	}
	return out
}

func TestNames(t *testing.T) {
	a := &Account{ID: "a", Prefix: "team", ExcludedModels: []string{"x-*"},
		ModelAlias: []ModelAlias{{Name: "m1", Alias: "one"}, {Name: "M2", Alias: "two", Fork: true, DisplayName: "Two"}, {Name: "m1", Alias: "uno"}}}
	got := a.names([]string{"m1", "m2", "x-3", "m4"}, false)
	if want := []string{"one", "team/one", "uno", "team/uno", "m2", "team/m2", "two", "team/two", "m4", "team/m4"}; !slices.Equal(publics(got), want) {
		t.Fatalf("names = %v, want %v", publics(got), want)
	}
	if n := got[6]; n.Upstream != "m2" || n.DisplayName != "Two" {
		t.Errorf("fork alias: %+v", n)
	}
	if got := a.names([]string{"m4", "team"}, true); !slices.Equal(publics(got), []string{"team/m4", "team", "team/team"}) {
		t.Errorf("forced names = %v", publics(got))
	}
}

func TestRenamed(t *testing.T) {
	body := json.RawMessage(`{ "messages":[{"role":"user","content":"model"}],"model" : "pub-a", "x":{"model":"keep"},"model":"pub-a"}`)
	req := llm.Request{Model: "pub-a", Native: &llm.Native{Format: llm.FormatOpenAIChat, Body: body}}
	got := Renamed(req, "up-a")
	want := `{ "messages":[{"role":"user","content":"model"}],"model" : "up-a", "x":{"model":"keep"},"model":"up-a"}`
	if got.Model != "up-a" || string(got.Native.Body) != want {
		t.Errorf("renamed: model %q, body %s", got.Model, got.Native.Body)
	}
	if string(req.Native.Body) != string(body) {
		t.Error("renamed changed the caller's request")
	}
	gemini := llm.Request{Model: "pub", Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[]}`)}}
	if got := Renamed(gemini, "up"); got.Model != "up" || string(got.Native.Body) != `{"contents":[]}` {
		t.Errorf("renamed a body without a model: %+v", got)
	}
}

func TestRoutingUsesUpstreamNames(t *testing.T) {
	var sent []string
	h := newHarness(t, Config{}, Account{ID: "a", ModelAlias: []ModelAlias{{Name: "up", Alias: "pub", Fork: true}}})
	h.r.attempt = func(ctx context.Context, ext string, a protocol.Account, req llm.Request) Stream {
		sent = append(sent, req.Model)
		return h.attempt(ctx, ext, a, req)
	}
	h.on("a", script{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Retryable: true, Scope: llm.ScopeModel, RetryAfterMS: 60000}}}, ok())
	h.run(h.req("pub"))
	evs := h.run(h.req("up"))
	if e := evs[0].Error; e == nil || e.Code != llm.CodeRateLimit {
		t.Errorf("the same model by its other name: %+v, want the block's rate_limit", evs[0])
	}
	h.now = h.now.Add(2 * time.Minute)
	h.runOK("up")
	if !slices.Equal(sent, []string{"up", "up"}) {
		t.Errorf("the extension was asked for %v, want [up up]", sent)
	}
}

func TestRouterModels(t *testing.T) {
	h := newHarness(t, Config{ForceModelPrefix: true},
		Account{ID: "cfg", Extension: "pluxy/test", Models: []ModelEntry{{Name: "up-a", Alias: "pub-a"}, {Name: "shared"}}},
		Account{ID: "cat", Prefix: "team", ModelAlias: []ModelAlias{{Name: "gemini-x", Alias: "gx", DisplayName: "GX"}, {Name: "gemini-x", Alias: "gx2"}}},
		Account{ID: "broken", Models: []ModelEntry{{Name: "shared"}}},
	)
	catalog := func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		switch a.ID {
		case "cfg":
			return &protocol.ModelList{OwnedBy: "openai", Models: []protocol.Model{{ID: "ignored"}}}, nil
		case "cat":
			return &protocol.ModelList{OwnedBy: "google", Models: []protocol.Model{
				{ID: "gemini-x", Name: "models/gemini-x", DisplayName: "Gemini X", Created: 7, ContextLength: 9},
				{ID: "other", OwnedBy: "someone"},
				{ID: "other", OwnedBy: "a repeat, left out"},
			}}, nil
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "down"}
	}
	h.r.UseCatalog(catalog)
	got := h.r.Models(context.Background())
	created := h.r.created.Unix()
	want := []protocol.Model{
		{ID: "pub-a", DisplayName: "pub-a", Created: created, OwnedBy: "openai"},
		{ID: "shared", DisplayName: "shared", Created: created, OwnedBy: "openai"},
		{ID: "team/gx", Name: "models/team/gx", DisplayName: "GX", Created: 7, ContextLength: 9, OwnedBy: "google"},
		{ID: "team/gx2", Name: "models/team/gx2", DisplayName: "Gemini X", Created: 7, ContextLength: 9, OwnedBy: "google"},
		{ID: "team/other", OwnedBy: "someone"},
	}
	if !reflect.DeepEqual(got, want) {
		gb, _ := json.MarshalIndent(got, "", " ")
		t.Errorf("models:\n%s", gb)
	}
	h.r.UseCatalog(nil)
	if got := h.r.Models(context.Background()); len(got) != 2 || got[0].OwnedBy != "pluxy/test" {
		t.Errorf("models without a catalog: %+v", got)
	}
}

func TestRoutingRefusesModelsOutsideTheList(t *testing.T) {
	h := newHarness(t, Config{},
		Account{ID: "cat", ModelAlias: []ModelAlias{{Name: "m1", Alias: "one"}}, ExcludedModels: []string{"m3"}},
		Account{ID: "cfg", Models: []ModelEntry{{Name: "own"}}},
		Account{ID: "empty"},
	)
	lists := map[string][]protocol.Model{"cat": {{ID: "m1"}, {ID: "m2"}, {ID: "m3"}}, "cfg": {{ID: "m2"}}}
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return &protocol.ModelList{Models: lists[a.ID]}, nil
	})
	served := func(model string) []string {
		h.attempts = nil
		evs := h.run(Request{LLM: llm.Request{Model: model}, Pin: "cat"})
		if evs[len(evs)-1].Type != llm.EventFinish {
			return nil
		}
		return h.attempts
	}
	for model, want := range map[string]bool{"one": true, "m2": true, "m1": false, "m3": false, "unknown": false} {
		if got := served(model) != nil; got != want {
			t.Errorf("account with a list, model %q: served %v, want %v", model, got, want)
		}
	}
	evs := h.run(Request{LLM: llm.Request{Model: "unknown"}, Pin: "cat"})
	if e := evs[0].Error; e == nil || e.Code != llm.CodeNotFound || e.ProviderCode != "model_not_found" {
		t.Errorf("refused model: %+v, want model_not_found", evs[0])
	}
	h.attempts = nil
	if evs := h.run(Request{LLM: llm.Request{Model: "m2"}, Pin: "cfg"}); evs[0].Error == nil {
		t.Errorf("an account with models of its own served a model only its extension lists")
	}
	if evs := h.run(Request{LLM: llm.Request{Model: "anything"}, Pin: "empty"}); evs[len(evs)-1].Type != llm.EventFinish {
		t.Errorf("an account with an empty list refused a model: %+v", evs[0])
	}
}

func TestModelListsAreKept(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a"})
	calls, fail := 0, true
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		calls++
		if fail {
			return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "down"}
		}
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m"}}}, nil
	})
	h.runOK("other")
	fail = false
	h.runOK("other")
	if calls != 1 {
		t.Fatalf("%d reads within a minute of a failed one, want 1", calls)
	}
	h.now = h.now.Add(catalogRetry)
	h.runOK("other")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		h.r.lists.mu.Lock()
		listed := h.r.lists.entries["a"].list != nil
		h.r.lists.mu.Unlock()
		if listed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no list read once the retry was due")
		}
	}
	if evs := h.run(h.req("other")); evs[0].Error == nil || calls != 2 {
		t.Fatalf("after the retry: %d reads, first event %+v; want the new list to refuse the model", calls, evs[0])
	}
	h.runOK("m")
	h.r.Models(context.Background())
	if calls != 2 {
		t.Errorf("%d reads, want the kept list used", calls)
	}
	if err := h.r.SetAccounts([]Account{{ID: "a"}}, nil); err != nil {
		t.Fatal(err)
	}
	h.runOK("m")
	if calls != 3 {
		t.Errorf("%d reads after the accounts were set again, want 3", calls)
	}
}

func TestModelListReadHasATimeLimit(t *testing.T) {
	old := catalogTimeout
	catalogTimeout = 50 * time.Millisecond
	defer func() { catalogTimeout = old }()
	h := newHarness(t, Config{}, Account{ID: "a"})
	h.r.UseCatalog(func(ctx context.Context, _ Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		<-ctx.Done()
		return nil, &llm.Error{Code: llm.CodeCancelled, Message: "cancelled"}
	})
	done := make(chan []llm.Event, 1)
	go func() { done <- h.run(h.req("any")) }()
	select {
	case evs := <-done:
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
			t.Fatalf("request failed: %+v", last.Error)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request waited for a model list read that never ends")
	}
}

func TestOldAccountsLeaveNoModelList(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a", Settings: json.RawMessage(`{"v":1}`)})
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m" + string(a.Settings[5])}}}, nil
	})
	accounts, creds := h.r.snapshot()
	if err := h.r.SetAccounts([]Account{{ID: "a", Settings: json.RawMessage(`{"v":2}`)}}, nil); err != nil {
		t.Fatal(err)
	}
	if l := h.r.accountLists(context.Background(), accounts[:1], creds, h.r.catalogFunc(), useView)[0].list; l != nil {
		t.Fatalf("old account's list = %+v, want none: its list went with it", l)
	}
	h.runOK("m2")
	h.r.lists.mu.Lock()
	n := len(h.r.lists.entries)
	h.r.lists.mu.Unlock()
	if n != 1 {
		t.Errorf("%d model lists kept, want 1: the old account's is not kept", n)
	}
}

func TestModelNames(t *testing.T) {
	h := newHarness(t, Config{ForceModelPrefix: true},
		Account{ID: "other", Extension: "other", Models: []ModelEntry{{Name: "wrong", Alias: "one"}}},
		Account{ID: "catalog", Extension: "codex", Prefix: "team", ExcludedModels: []string{"excluded"}, ModelAlias: []ModelAlias{{Name: "up", Alias: "coding", DisplayName: "Coding"}}},
		Account{ID: "config", Extension: "codex", Models: []ModelEntry{{Name: "up", Alias: "one"}, {Name: "later", Alias: "team/coding"}}},
	)
	reads := 0
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		reads++
		return &protocol.ModelList{Models: []protocol.Model{{ID: "up"}, {ID: "excluded"}}}, nil
	})
	want := []Name{{Public: "team/coding", Upstream: "up", Base: "up", DisplayName: "Coding"}}
	for range 2 {
		if got := h.r.ModelNames(t.Context(), Everyone, "codex"); !reflect.DeepEqual(got, want) {
			t.Fatalf("names = %+v, want %+v", got, want)
		}
	}
	if reads != 1 {
		t.Fatalf("catalog reads = %d, want the one catalog-backed account", reads)
	}
}

func TestModelNamesMatchInAnyCase(t *testing.T) {
	for _, c := range []struct{ a, b string }{
		{"gpt-5", "GPT-5"}, {"Pro(High)", "pro(high)"}, {"team/", "TEAM/"}, {"claude-sonnet-5-5", "Claude-Sonnet-5-5"},
	} {
		if !SameModel(c.a, c.b) {
			t.Errorf("SameModel(%q, %q) = false", c.a, c.b)
		}
	}
	if SameModel("gpt-5", "gpt-5 ") || SameModel("gpt-5", "gpt5") {
		t.Error("SameModel matched names that differ in more than case")
	}

	pooled := Account{ID: "p", Extension: claudeExt, Models: []ModelEntry{{Name: "up-1", Alias: "Pro"}, {Name: "up-2", Alias: "pro"}}}
	if !pooled.hasPool() {
		t.Error("entries whose aliases differ only in case are not one pool")
	}
	if got := pooled.members("PRO", "", false); len(got) != 2 {
		t.Errorf("members of PRO = %+v, want up-1 and up-2", got)
	}
	ph := newHarness(t, Config{}, pooled)
	m := ph.members()
	for _, name := range []string{"pro", "PRO", "Pro"} {
		m.ask(ph.req(name))
	}
	m.want("p/up-1", "p/up-2", "p/up-1")

	if err := ValidateChains(map[string][]Step{"opus": {{Model: "opus"}}, "OPUS": {{Model: "sol"}}}); err == nil {
		t.Error("two chains whose names differ only in case were accepted")
	}
	if err := ValidateChains(map[string][]Step{"opus": {{Model: "Opus"}, {Model: "sol"}}}); err != nil {
		t.Errorf("a chain whose step names the chain in another case: %v", err)
	}

	h := newChainHarness(t, Config{Chains: opusChain(), MaxWaitMS: 600_000, Strategy: StrategyFillFirst}, chainAccounts()...)
	if a := h.served("OPUS", ""); a.Account != "c1" || a.Model != "opus" || a.Step != 1 {
		t.Errorf("OPUS served by %+v, want the opus chain's step 1 on c1 with upstream opus", a)
	}
	if a := h.served("Sol", ""); a.Account != "x1" || a.Model != "sol" {
		t.Errorf("Sol served by %+v, want x1 with upstream sol", a)
	}

	rr := newHarness(t, Config{Strategy: StrategyRoundRobin}, Account{ID: "a", Models: []ModelEntry{{Name: "gpt-5"}}}, Account{ID: "b", Models: []ModelEntry{{Name: "gpt-5"}}})
	for _, name := range []string{"gpt-5", "GPT-5", "gpt-5", "GPT-5"} {
		rr.runOK(name)
	}
	rr.wantAttempts("a", "b", "a", "b")

	named := newHarness(t, Config{Chains: map[string][]Step{"big": {{Model: "Opus-X"}}}},
		Account{ID: "c", Extension: claudeExt, Models: []ModelEntry{{Name: "Opus-X", DisplayName: "Opus X"}}})
	for _, n := range named.r.ModelNames(context.Background(), Everyone, claudeExt) {
		if n.Public == "big" && n.DisplayName != "Opus X" {
			t.Errorf("chain big's display name = %q, want its step's Opus X", n.DisplayName)
		}
	}

	h = newChainHarness(t, Config{},
		Account{ID: "a", Extension: claudeExt, Models: []ModelEntry{{Name: "Sonnet"}}},
		Account{ID: "b", Extension: claudeExt, Models: []ModelEntry{{Name: "sonnet"}}})
	var ids []string
	for _, m := range h.r.servedModels(context.Background(), Everyone, useView, false) {
		ids = append(ids, m.ID)
	}
	if len(ids) != 1 {
		t.Errorf("listed %v; names that differ only in case are one model", ids)
	}
}

func TestNativeEntries(t *testing.T) {
	h := newHarness(t, Config{},
		Account{ID: "other", Extension: "other"},
		Account{ID: "first", Extension: "codex"},
		Account{ID: "second", Extension: "codex"},
	)
	entry := func(format, slug, note string) *protocol.NativeModel {
		return &protocol.NativeModel{Format: format, Entry: json.RawMessage(`{"slug":"` + slug + `","note":"` + note + `"}`)}
	}
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		switch a.ID {
		case "first":
			return &protocol.ModelList{Models: []protocol.Model{
				{ID: "up", Native: entry(protocol.NativeModelsCodex, "up", "first")},
				{ID: "anthropic", Native: entry(protocol.NativeModelsAnthropic, "anthropic", "first")},
				{ID: "plain"},
			}}, nil
		case "second":
			return &protocol.ModelList{Models: []protocol.Model{
				{ID: "up", Native: entry(protocol.NativeModelsCodex, "up", "second")},
				{ID: "only-second", Native: entry(protocol.NativeModelsCodex, "only-second", "second")},
			}}, nil
		}
		return &protocol.ModelList{Models: []protocol.Model{{ID: "foreign", Native: entry(protocol.NativeModelsCodex, "foreign", "other")}}}, nil
	})
	got := map[string]string{}
	for id, e := range h.r.NativeEntries(t.Context(), "codex", protocol.NativeModelsCodex) {
		got[id] = string(e)
	}
	want := map[string]string{"up": `{"slug":"up","note":"first"}`, "only-second": `{"slug":"only-second","note":"second"}`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v: the extension's accounts only, the format asked for, the first account's entry for a shared model", got, want)
	}
}

func (a *Account) resolve(model, thinking string, forcePrefix bool, catalog []string) (Name, bool) {
	n, _, miss := a.lookup(model, thinking, forcePrefix, catalog, false)
	return n, miss.Reason == ""
}
