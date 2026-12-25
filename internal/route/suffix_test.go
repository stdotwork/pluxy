package route

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestSuffixedAliasIsTriedBeforeTheBareName(t *testing.T) {
	models := Account{ID: "models", Prefix: "team", Models: []ModelEntry{
		{Name: "up-bare", Alias: "pro"}, {Name: "up-high", Alias: "pro(High)"}, {Name: "up-8k", Alias: "only(8192)"}}}
	listed := Account{ID: "listed", ModelAlias: []ModelAlias{{Name: "up-bare", Alias: "pro"}, {Name: "up-high", Alias: "pro(high)"}}}
	anyModel := Account{ID: "any", ModelAlias: []ModelAlias{{Name: "up-bare", Alias: "pro"}, {Name: "up-high", Alias: "pro(high)"}}}
	catalog := []string{"up-bare", "up-high"}
	cases := []struct {
		a        Account
		catalog  []string
		model    string
		thinking string
		upstream string
	}{
		{models, nil, "pro", "high", "up-high"},
		{models, nil, "team/pro", "high", "up-high"},
		{models, nil, "pro", "low", "up-bare"},
		{models, nil, "pro", "", "up-bare"},
		{models, nil, "only", "8192", "up-8k"},
		{models, nil, "only", "", ""},
		{models, nil, "only", "high", ""},
		{models, nil, "Pro", "HIGH", "up-high"},
		{models, nil, "TEAM/pro", "high", "up-high"},
		{listed, catalog, "PRO", "high", "up-high"},
		{listed, catalog, "pro", "high", "up-high"},
		{listed, catalog, "pro", "low", "up-bare"},
		{anyModel, nil, "pro", "high", "up-high"},
		{anyModel, nil, "pro", "low", "up-bare"},
		{anyModel, nil, "other", "high", "other"},
	}
	for _, c := range cases {
		n, ok := c.a.resolve(c.model, c.thinking, false, c.catalog)
		upstream := n.Upstream
		if upstream != c.upstream || ok != (c.upstream != "") {
			t.Errorf("account %s, resolve(%q, %q) = %q, %v; want %q", c.a.ID, c.model, c.thinking, upstream, ok, c.upstream)
		}
	}
}

type sent struct {
	model, body, suffix, effort, attempt, reply string
}

func ask(t *testing.T, h *harness, model, thinking string) sent {
	t.Helper()
	var got sent
	req := h.req(model)
	req.LLM.Options = llm.Options{ThinkingSuffix: thinking, ReasoningEffort: llm.ThinkingEffort(thinking)}
	req.LLM.Native = &llm.Native{Format: llm.FormatOpenAIChat, Body: []byte(`{"model":"` + model + `"}`)}
	req.Attempting = func(a Attempt) { got.attempt, got.reply = a.Model, a.ReplyModel }
	req.Attempt = func(_ context.Context, _ string, _ protocol.Account, r llm.Request) Stream {
		got.model, got.body, got.suffix, got.effort = r.Model, string(r.Native.Body), r.Options.ThinkingSuffix, r.Options.ReasoningEffort
		return &fakeStream{events: ok()}
	}
	if evs := h.run(req); evs[len(evs)-1].Type == llm.EventError {
		t.Fatalf("%s(%s): %v", model, thinking, evs[len(evs)-1].Error)
	}
	return got
}

func TestUpstreamSuffixIsSentAsTheThinkingSetting(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a", Models: []ModelEntry{
		{Name: "up(low)", Alias: "fast"}, {Name: "up-b(8192)", Alias: "budget"}, {Name: "up-c", Alias: "plain"},
		{Name: "up-d(max)", Alias: "slow(high)", ForceMapping: true}}})
	cases := []struct {
		model, thinking string
		want            sent
	}{
		{"fast", "", sent{"up", `{"model":"up"}`, "low", "low", "up", ""}},
		{"fast", "high", sent{"up", `{"model":"up"}`, "low", "low", "up", ""}},
		{"budget", "none", sent{"up-b", `{"model":"up-b"}`, "8192", "medium", "up-b", ""}},
		{"plain", "high", sent{"up-c", `{"model":"up-c"}`, "high", "high", "up-c", ""}},
		{"slow", "high", sent{"up-d", `{"model":"up-d"}`, "max", "max", "up-d", "slow(high)"}},
	}
	for _, c := range cases {
		if got := ask(t, h, c.model, c.thinking); got != c.want {
			t.Errorf("%s(%s): sent %+v, want %+v", c.model, c.thinking, got, c.want)
		}
	}

	h = newHarness(t, Config{}, Account{ID: "any", ModelAlias: []ModelAlias{{Name: "up-e(minimal)", Alias: "loose"}}})
	if got, want := ask(t, h, "loose", ""), (sent{"up-e", `{"model":"up-e"}`, "minimal", "minimal", "up-e", ""}); got != want {
		t.Errorf("loose on an account that serves any model: sent %+v, want %+v", got, want)
	}
}

func TestPoolMembersThatDifferOnlyBySuffix(t *testing.T) {
	h := newHarness(t, Config{}, pooled("a", "up(low)", "up(high)"))
	var got []string
	for range 4 {
		got = append(got, ask(t, h, "pub", "").suffix)
	}
	if want := []string{"low", "high", "low", "high"}; !slices.Equal(got, want) {
		t.Errorf("suffixes sent %v, want %v", got, want)
	}

	h = newHarness(t, Config{}, pooled("a", "up(low)", "up(high)"))
	got = nil
	req := h.req("pub")
	req.Attempt = func(_ context.Context, _ string, _ protocol.Account, r llm.Request) Stream {
		got = append(got, r.Options.ThinkingSuffix)
		return &fakeStream{events: modelDown(time.Minute)}
	}
	h.run(req)
	if want := []string{"low"}; !slices.Equal(got, want) {
		t.Errorf("attempts %v after the model was rate limited, want %v: the members share its cooldown", got, want)
	}

	h = newHarness(t, Config{SessionAffinity: &AffinityConfig{}}, pooled("a", "up(low)", "up(high)"))
	ask(t, h, "pub", "")
	got = nil
	for range 3 {
		var suffix string
		req := h.req("pub")
		req.Session = "chat"
		req.Attempt = func(_ context.Context, _ string, _ protocol.Account, r llm.Request) Stream {
			suffix = r.Options.ThinkingSuffix
			return &fakeStream{events: ok()}
		}
		h.run(req)
		got = append(got, suffix)
	}
	if want := []string{"high", "high", "high"}; !slices.Equal(got, want) {
		t.Errorf("a conversation was sent %v, want it kept on the member that served it, %v", got, want)
	}
}

func TestSuffixedChainAndPlan(t *testing.T) {
	h := newHarness(t, Config{Chains: map[string][]Step{"best(high)": {{Model: "second"}}, "best": {{Model: "first"}}}},
		Account{ID: "a", Models: []ModelEntry{{Name: "up-a", Alias: "first"}, {Name: "up-b", Alias: "second"}, {Name: "up-c", Alias: "pro"}, {Name: "up-d(low)", Alias: "pro(high)"}}},
	)
	for _, c := range []struct{ model, thinking, upstream string }{
		{"best", "high", "up-b"}, {"best", "low", "up-a"}, {"best", "", "up-a"},
	} {
		if got := ask(t, h, c.model, c.thinking).model; got != c.upstream {
			t.Errorf("chain %s(%s) sent %q, want %q", c.model, c.thinking, got, c.upstream)
		}
	}
	for model, want := range map[string]string{"pro": "up-c", "pro(high)": "up-d", "pro(low)": "up-c", "best(high)": "up-b"} {
		p := h.r.Plan(context.Background(), PlanRequest{Model: model})
		if len(p.Order) != 1 || p.Order[0].Model != want {
			t.Errorf("Plan(%q) = %+v, want one line for %s", model, p.Order, want)
		}
	}
	listed := map[string]string{}
	for _, m := range h.r.ServedModels(context.Background()) {
		listed[m.ID] = m.Upstream
	}
	if listed["pro(high)"] != "up-d" || listed["pro"] != "up-c" {
		t.Errorf("listed %v, want pro(high) for up-d beside pro for up-c", listed)
	}
}

func TestModelEntryDisplayName(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a", Prefix: "team",
		Models: []ModelEntry{{Name: "up-a", Alias: "named", DisplayName: "Named A"}, {Name: "up-b", DisplayName: "Plain B"}, {Name: "up-c"},
			{Name: "up-d", Alias: "dee"}, {Name: "up-e", Alias: "e"}},
		ModelAlias: []ModelAlias{{Name: "named", Alias: "again", Fork: true}, {Name: "named", Alias: "other", DisplayName: "Other A"},
			{Name: "dee", Alias: "dee-again", Fork: true}, {Name: "e", Alias: "e-renamed"}}})
	got, names := map[string]string{}, map[string]string{}
	for _, m := range h.r.ServedModels(context.Background()) {
		got[m.ID] = m.DisplayName
	}
	for _, n := range h.r.ModelNames(context.Background(), Everyone, "") {
		names[n.Public] = n.DisplayName
	}
	for id, want := range map[string]string{"named": "Named A", "team/named": "Named A", "again": "Named A", "other": "Other A", "up-b": "Plain B", "up-c": "up-c",
		"dee": "dee", "dee-again": "dee", "team/dee-again": "dee", "e-renamed": "e"} {
		if got[id] != want {
			t.Errorf("%s listed as %q, want %q (all: %v)", id, got[id], want, got)
		}
		if names[id] != want {
			t.Errorf("%s named as %q, want %q (all: %v)", id, names[id], want, names)
		}
	}
}
