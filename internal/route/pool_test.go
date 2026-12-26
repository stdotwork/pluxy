package route

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func pooled(id string, upstreams ...string) Account {
	a := Account{ID: id}
	for _, up := range upstreams {
		a.Models = append(a.Models, ModelEntry{Name: up, Alias: "pub"})
	}
	return a
}

type memberScripts struct {
	h       *harness
	scripts map[string][]script
	sent    []string
}

func (h *harness) members() *memberScripts {
	return &memberScripts{h: h, scripts: map[string][]script{}}
}

func (m *memberScripts) on(member string, replies ...script) { m.scripts[member] = replies }

func (m *memberScripts) ask(req Request) llm.Event {
	m.h.t.Helper()
	req.Attempt = func(_ context.Context, _ string, a protocol.Account, r llm.Request) Stream {
		member := a.ID + "/" + r.Model
		m.sent = append(m.sent, member)
		ss := m.scripts[member]
		if len(ss) == 0 {
			return &fakeStream{events: ok()}
		}
		if len(ss) > 1 {
			m.scripts[member] = ss[1:]
		}
		return &fakeStream{events: ss[0]}
	}
	evs := m.h.run(req)
	return evs[len(evs)-1]
}

func (m *memberScripts) want(want ...string) {
	m.h.t.Helper()
	if !slices.Equal(m.sent, want) {
		m.h.t.Errorf("sent to %v, want %v", m.sent, want)
	}
	m.sent = nil
}

func modelDown(retryAfter time.Duration) script {
	return fail(llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeModel, RetryAfterMS: retryAfter.Milliseconds()})
}

func TestPoolTakesTurns(t *testing.T) {
	h := newHarness(t, Config{}, pooled("p", "m1", "m2", "m3"))
	m := h.members()
	for range 4 {
		m.ask(h.req("pub"))
	}
	m.want("p/m1", "p/m2", "p/m3", "p/m1")
	m.ask(h.req("other"))
	m.want()
}

func TestPoolTurnsPerName(t *testing.T) {
	a := pooled("p", "m1", "m2")
	a.Models = append(a.Models, ModelEntry{Name: "m1", Alias: "two"}, ModelEntry{Name: "m2", Alias: "two"})
	h := newHarness(t, Config{}, a)
	m := h.members()
	m.ask(h.req("pub"))
	m.ask(h.req("two"))
	m.ask(h.req("pub"))
	m.want("p/m1", "p/m1", "p/m2")
}

func TestPoolTriesTheNextMemberBeforeAnotherAccount(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyRoundRobin}, pooled("p", "m1", "m2"), Account{ID: "b", Models: []ModelEntry{{Name: "b-up", Alias: "pub"}}})
	m := h.members()
	m.on("p/m1", modelDown(time.Minute))
	m.ask(h.req("pub"))
	m.want("p/m1", "p/m2")

	m.ask(h.req("pub"))
	m.ask(h.req("pub"))
	m.want("b/b-up", "p/m2")
}

func TestPoolMovesToTheNextMemberOnAnUpstreamFailure(t *testing.T) {
	upstream := fail(llm.Error{Code: llm.CodeUpstream, Status: 500, Scope: llm.ScopeEndpoint})
	h := newHarness(t, Config{Strategy: StrategyRoundRobin}, pooled("p", "m1", "m2"), Account{ID: "b", Models: []ModelEntry{{Name: "b-up", Alias: "pub"}}})
	m := h.members()
	m.on("p/m1", upstream)
	if ev := m.ask(h.req("pub")); ev.Type == llm.EventError {
		t.Fatalf("the pool's second member should have answered: %+v", ev.Error)
	}
	m.want("p/m1", "p/m2")

	m.ask(h.req("pub"))
	m.want("b/b-up")
	m.on("p/m2", upstream)
	ev := m.ask(h.req("pub"))
	if ev.Type != llm.EventError || ev.Error.Code != llm.CodeUpstream {
		t.Fatalf("a failure every member gives goes back to the client, got %+v", ev)
	}
	m.want("p/m2")
}

func TestPoolSkipsACoolingMember(t *testing.T) {
	h := newHarness(t, Config{}, pooled("p", "m1", "m2", "m3"))
	m := h.members()
	m.on("p/m2", modelDown(time.Minute))
	for range 4 {
		m.ask(h.req("pub"))
	}
	m.want("p/m1", "p/m2", "p/m3", "p/m3", "p/m1")
}

func TestPoolMovesOnWhenEveryMemberIsDown(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, pooled("p", "m1", "m2"), Account{ID: "b", Models: []ModelEntry{{Name: "b-up", Alias: "pub"}}})
	m := h.members()
	m.on("p/m1", modelDown(time.Minute))
	m.on("p/m2", modelDown(time.Minute))
	if ev := m.ask(h.req("pub")); ev.Type != llm.EventFinish {
		t.Fatalf("request failed: %+v", ev.Error)
	}
	m.want("p/m1", "p/m2", "b/b-up")
}

func TestPoolLeavesTheAccountOnACredentialWideFailure(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, pooled("p", "m1", "m2"), Account{ID: "b", Models: []ModelEntry{{Name: "b-up", Alias: "pub"}}})
	m := h.members()
	m.on("p/m1", rateLimited(time.Minute))
	m.ask(h.req("pub"))
	m.want("p/m1", "b/b-up")
}

func TestPoolDoesNotMoveAfterTheReplyStarted(t *testing.T) {
	h := newHarness(t, Config{}, pooled("p", "m1", "m2"))
	m := h.members()
	m.on("p/m1", script{start(), {Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Retryable: true, Scope: llm.ScopeModel}}})
	if ev := m.ask(h.req("pub")); ev.Type != llm.EventError {
		t.Errorf("last event %+v, want the error after the reply started", ev)
	}
	m.want("p/m1")
}

func TestPoolKeepsASessionOnItsMember(t *testing.T) {
	h := newHarness(t, Config{SessionAffinity: &AffinityConfig{}}, pooled("p", "m1", "m2"))
	m := h.members()
	s1 := Request{LLM: llm.Request{Model: "pub"}, Tenant: "t", Session: "s1"}
	m.ask(s1)
	m.ask(s1)
	m.ask(h.req("pub"))
	m.ask(s1)
	m.want("p/m1", "p/m1", "p/m2", "p/m1")

	m.on("p/m1", modelDown(time.Minute))
	m.ask(s1)
	m.want("p/m1", "p/m2")
}

func TestPoolEachMemberRepliesUnderItsOwnEntry(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "p", Models: []ModelEntry{{Name: "m1", Alias: "pub", ForceMapping: true}, {Name: "m2", Alias: "pub"}}})
	var carried []string
	for range 2 {
		req := h.req("pub")
		req.Attempting = func(a Attempt) { carried = append(carried, a.Model+"="+a.ReplyModel) }
		h.run(req)
	}
	if want := []string{"m1=pub", "m2="}; !slices.Equal(carried, want) {
		t.Errorf("attempts carried %q, want %q", carried, want)
	}
}

func TestPoolIsOneAccountWhenSayingWhy(t *testing.T) {
	h := newHarness(t, Config{}, pooled("p", "m1", "m2"))
	if got := h.runWhy(h.req("pub")); !slices.Equal(got, []chosen{{"p", WhyOnly}}) {
		t.Errorf("chosen %v, want p as the only account", got)
	}
}

func TestPoolListedOnce(t *testing.T) {
	h := newHarness(t, Config{}, pooled("p", "m1", "m2"), Account{ID: "q", Models: []ModelEntry{{Name: "m3", Alias: "pub"}}})
	var ids []string
	for _, s := range h.r.ServedModels(context.Background()) {
		ids = append(ids, s.ID)
		if s.ID == "pub" && !slices.Equal(s.Accounts, []string{"p", "q"}) {
			t.Errorf("pub is served by %v, want [p q]", s.Accounts)
		}
	}
	if !slices.Equal(ids, []string{"pub"}) {
		t.Errorf("listed %v, want pub once", ids)
	}
	a := pooled("p", "m1", "m2", "m1")
	a.ModelAlias = []ModelAlias{{Name: "pub", Alias: "alias", Fork: true}}
	var got []string
	for _, n := range a.Names(nil, false) {
		got = append(got, n.Public+"="+n.Upstream)
	}
	if want := []string{"pub=m1", "alias=m1", "pub=m2", "alias=m2"}; !slices.Equal(got, want) {
		t.Errorf("names %v, want %v", got, want)
	}
}

func TestPoolPlanListsEveryMember(t *testing.T) {
	h := newHarness(t, Config{}, pooled("p", "m1", "m2", "m3"))
	m := h.members()
	m.on("p/m3", modelDown(time.Minute))
	m.ask(h.req("pub"))
	m.ask(h.req("pub"))
	m.ask(h.req("pub"))
	m.want("p/m1", "p/m2", "p/m3", "p/m1")
	p := h.r.Plan(context.Background(), PlanRequest{Model: "pub"})
	var order []string
	for _, s := range p.Order {
		order = append(order, s.ID+"/"+s.Model)
		if s.Pick != WhyOnly || s.Via == nil || s.Via.Alias != s.Model {
			t.Errorf("plan entry %s/%s picked %q via %+v, want %q via its own member", s.ID, s.Model, s.Pick, s.Via, WhyOnly)
		}
	}
	if want := []string{"p/m1", "p/m2"}; !slices.Equal(order, want) {
		t.Errorf("plan order %v, want %v", order, want)
	}
	if len(p.LeftOut) != 1 || p.LeftOut[0].State != HealthCooling {
		t.Errorf("plan left out %+v, want m3 cooling", p.LeftOut)
	}
}

func TestPoolFailsOverFromTheSessionMemberToTheNext(t *testing.T) {
	h := newHarness(t, Config{SessionAffinity: &AffinityConfig{}}, pooled("p", "m1", "m2", "m3"))
	m := h.members()
	s1 := Request{LLM: llm.Request{Model: "pub"}, Tenant: "t", Session: "s1"}
	m.ask(s1)
	m.ask(h.req("pub"))
	m.want("p/m1", "p/m2")

	m.on("p/m1", modelDown(time.Minute))
	m.ask(s1)
	m.want("p/m1", "p/m2")
}

func TestPoolIsRankedByTheMemberItWouldSend(t *testing.T) {
	perModel := func(soon, late string) func(time.Time) *protocol.Quota {
		return func(now time.Time) *protocol.Quota {
			return &protocol.Quota{Limits: []protocol.QuotaLimit{
				{ID: "weekly_" + soon, UsedPercent: pct(10), ResetsAt: now.Add(day).Unix(), WindowSeconds: int64(week / time.Second), Models: []string{soon}},
				{ID: "weekly_" + late, UsedPercent: pct(10), ResetsAt: now.Add(6 * day).Unix(), WindowSeconds: int64(week / time.Second), Models: []string{late}},
			}}
		}
	}
	h, _ := soonestHarness(t, map[string]func(time.Time) *protocol.Quota{
		"p": perModel("m1", "m2"),
		"b": weeklyIn(3 * day),
	}, Config{}, pooled("p", "m1", "m2"), Account{ID: "b", Models: []ModelEntry{{Name: "b-up", Alias: "pub"}}})
	m := h.members()
	m.ask(h.req("pub"))
	m.want("p/m1")
	wantOrder(t, planOrder(h, "pub"), "b", "p", "p")
	m.ask(h.req("pub"))
	m.want("b/b-up")
}

func suffixedPool() Account {
	a := pooled("p", "m1", "m2", "m3")
	a.Models = append(a.Models, ModelEntry{Name: "m4", Alias: "pub(high)"})
	return a
}

func thinkingReq(model, thinking, session string) Request {
	return Request{LLM: llm.Request{Model: model, Options: llm.Options{ThinkingSuffix: thinking}}, Tenant: "t", Session: session}
}

func TestPoolTurnsApartFromANameWithASuffix(t *testing.T) {
	h := newHarness(t, Config{}, suffixedPool())
	m := h.members()
	m.ask(thinkingReq("pub", "", ""))
	m.ask(thinkingReq("pub", "high", ""))
	m.ask(thinkingReq("pub", "", ""))
	m.want("p/m1", "p/m4", "p/m2")
}

func TestPoolKeepsASessionOnItsMemberBesideANameWithASuffix(t *testing.T) {
	h := newHarness(t, Config{SessionAffinity: &AffinityConfig{}}, suffixedPool())
	m := h.members()
	m.ask(thinkingReq("pub", "", "s1"))
	m.ask(thinkingReq("pub", "high", "s1"))
	m.ask(thinkingReq("pub", "", "s1"))
	m.want("p/m1", "p/m4", "p/m1")
}

func TestPoolKeepsASessionOnItsMemberAcrossThinkingSuffixes(t *testing.T) {
	h := newHarness(t, Config{SessionAffinity: &AffinityConfig{}}, pooled("p", "m1", "m2", "m3"))
	m := h.members()
	m.ask(thinkingReq("pub", "", "s1"))
	m.ask(thinkingReq("pub", "high", "s1"))
	m.ask(thinkingReq("pub", "low", ""))
	m.ask(thinkingReq("pub", "", ""))
	m.want("p/m1", "p/m1", "p/m2", "p/m3")
}

func TestPoolPlanTurnsApartFromANameWithASuffix(t *testing.T) {
	h := newHarness(t, Config{}, suffixedPool())
	m := h.members()
	m.ask(thinkingReq("pub", "high", ""))
	m.want("p/m4")
	p := h.r.Plan(context.Background(), PlanRequest{Model: "pub"})
	if len(p.Order) == 0 || p.Order[0].Model != "m1" {
		t.Errorf("plan order %+v, want m1 first", p.Order)
	}
}

func TestOverlappingPoolRequestsSendDifferentMembers(t *testing.T) {
	h := newHarness(t, Config{}, pooled("p", "m1", "m2"))
	r := h.r
	accounts, creds := r.knownSnapshot()
	open := func() *call {
		c := r.Generate(context.Background(), h.req("pub")).(*call)
		c.name = "pub"
		c.steps, c.chain, _ = r.stepsFor("pub", "")
		c.capable, _ = split(r.targets(c.steps, accounts, r.served(context.Background(), accounts, creds, r.catalogFunc())))
		return c
	}
	first, second := open(), open()
	a := first.capable[0].a
	first.nextMember(first.capable, 0, a)
	second.nextMember(second.capable, 0, a)
	sentFirst := first.capable[first.member(first.capable, 0, a)].model
	sentSecond := second.capable[second.member(second.capable, 0, a)].model
	if sentFirst == sentSecond {
		t.Errorf("two overlapping requests both sent %s", sentFirst)
	}
	if next := r.state.poolTurn(a.ID, poolKey(first.rotationKey(0), "pub"), false); next != 2 {
		t.Errorf("turn after two requests = %d, want 2", next)
	}
}

func TestPoolRankedAgainLaterInACallReadsTheTurnAgain(t *testing.T) {
	h := newHarness(t, Config{}, pooled("p", "m1", "m2"))
	r := h.r
	accounts, creds := r.knownSnapshot()
	c := r.Generate(context.Background(), h.req("pub")).(*call)
	c.name = "pub"
	c.steps, c.chain, _ = r.stepsFor("pub", "")
	c.capable, _ = split(r.targets(c.steps, accounts, r.served(context.Background(), accounts, creds, r.catalogFunc())))
	a := c.capable[0].a
	c.nextMember(c.capable, 0, a)
	r.state.poolTurn(a.ID, poolKey(c.rotationKey(0), "pub"), true)
	ranked := c.capable[c.nextMember(c.capable, 0, a)]
	if ranked.model != "m2" {
		t.Errorf("ranked again by %s after another request took the first turn, want m2", ranked.model)
	}
	if sent := c.capable[c.member(c.capable, 0, a)]; sent != ranked {
		t.Errorf("ranked by %s, sent %s", ranked.model, sent.model)
	}
}

func TestAPoolCountsOnceTowardTheProviderPause(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), pooled("p", "m1", "m2", "m3"))
	m := h.members()
	for _, member := range []string{"p/m1", "p/m2", "p/m3"} {
		m.on(member, serverError())
	}
	for i := 1; i <= 4; i++ {
		if ev := m.ask(h.req("pub")); ev.Type != llm.EventError || ev.Error.ProviderCode == ProviderPaused {
			t.Fatalf("request %d: %+v, want the upstream's error and no pause", i, ev)
		}
		if got := len(m.sent); got != 3 {
			t.Fatalf("request %d sent %v, want one try of each member", i, m.sent)
		}
		m.sent = nil
	}
	if ev := m.ask(h.req("pub")); ev.Type != llm.EventError || ev.Error.ProviderCode == ProviderPaused {
		t.Fatalf("the fifth request: %+v, want it tried", ev)
	}
	m.sent = nil
	wantPaused(t, []llm.Event{m.ask(h.req("pub"))})
	m.want()
}

func TestPoolRequestsCutTogetherCountAsOneFailure(t *testing.T) {
	const streams = 30
	r, err := New(noBlocks(Config{}), []Account{pooled("p", "m1", "m2", "m3")}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sent, ended sync.WaitGroup
	sent.Add(streams)
	for range streams {
		ended.Go(func() {
			attempts := 0
			c := r.Generate(context.Background(), Request{
				LLM: llm.Request{Model: "pub"},
				Attempt: func(context.Context, string, protocol.Account, llm.Request) Stream {
					if attempts++; attempts == 1 {
						sent.Done()
						sent.Wait()
					}
					return &fakeStream{events: serverError()}
				},
			})
			defer c.Close()
			c.Next()
			if attempts != 3 {
				t.Errorf("a request tried %d members, want 3", attempts)
			}
		})
	}
	ended.Wait()
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	for _, p := range r.state.pauses {
		if p.fails != 1 || !p.until.IsZero() {
			t.Errorf("counted %d failures, paused until %v; want 1 and no pause", p.fails, p.until)
		}
	}
	if len(r.state.pauses) != 1 {
		t.Errorf("%d pause records, want 1", len(r.state.pauses))
	}
}

func TestAPoolAndAnotherAccountCountOnceEach(t *testing.T) {
	h := newHarness(t, noBlocks(Config{Strategy: StrategyFillFirst, PauseProviderAfter: pausedAfter(2), MaxProviderAttempts: pausedAfter(0)}),
		pooled("p", "m1", "m2", "m3"), Account{ID: "b", Models: []ModelEntry{{Name: "b-up", Alias: "pub"}}})
	m := h.members()
	for _, member := range []string{"p/m1", "p/m2", "p/m3", "b/b-up"} {
		m.on(member, retryableServerError())
	}
	m.ask(h.req("pub"))
	m.want("p/m1", "p/m2", "p/m3", "b/b-up")
	wantPaused(t, []llm.Event{m.ask(h.req("pub"))})
	m.want()
}

func TestAnAnswerEndsAPoolsFailureInTheRequest(t *testing.T) {
	h := newHarness(t, noBlocks(Config{PauseProviderAfter: pausedAfter(2)}), pooled("p", "m1", "m2"))
	m := h.members()
	cut := script{start(), {Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Status: 500, Scope: llm.ScopeEndpoint}}}
	m.on("p/m1", serverError())
	m.on("p/m2", cut, serverError())
	m.ask(h.req("pub"))
	m.want("p/m1", "p/m2")
	m.ask(h.req("pub"))
	m.sent = nil
	wantPaused(t, []llm.Event{m.ask(h.req("pub"))})
}

func retryableServerError() script {
	return fail(llm.Error{Code: llm.CodeUpstream, Status: 500, Retryable: true, Scope: llm.ScopeEndpoint, Message: "upstream returned 500 Internal Server Error"})
}
