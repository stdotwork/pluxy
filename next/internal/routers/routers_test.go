package routers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/breaker"
	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/internal/hooks"
	"github.com/stdotwork/pluxy/next/protocol"
)

type fakeCaller struct {
	answer func(ctx context.Context, budget time.Duration, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error)
	calls  []protocol.RouteCall
	budget []time.Duration
}

func (f *fakeCaller) Route(ctx context.Context, budget time.Duration, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
	f.calls = append(f.calls, call)
	f.budget = append(f.budget, budget)
	return f.answer(ctx, budget, call)
}

func answer(res protocol.RouteResult) *fakeCaller {
	return &fakeCaller{answer: func(context.Context, time.Duration, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
		return res, nil
	}}
}

func failing(err *hooks.Error) *fakeCaller {
	return &fakeCaller{answer: func(context.Context, time.Duration, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
		return protocol.RouteResult{}, err
	}}
}

var epoch = time.Unix(1_800_000_000, 0)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func ptr(n int) *int { return &n }

func strategyPkg(t *testing.T, c Caller) (*Package, *Router, *clock) {
	t.Helper()
	p, err := New("acme/pace", "Acme pace", Decls{Strategies: []StrategyDecl{{ID: "weekly", Title: "Weekly", Summary: "Paces the week."}}}, c)
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: epoch}
	p.now = clk.now
	return p, p.Strategies()[0], clk
}

func modelPkg(t *testing.T, c Caller) (*Package, *Router, *clock) {
	t.Helper()
	p, err := New("acme/auto", "Acme auto", Decls{Models: []ModelDecl{{ID: "auto", Title: "Auto", Summary: "Picks a model."}}}, c)
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: epoch}
	p.now = clk.now
	return p, p.Models()[0], clk
}

func candidates(ids ...string) protocol.RouteStrategyRequest {
	req := protocol.RouteStrategyRequest{Model: "m", Reason: protocol.RouteFirst}
	for _, id := range ids {
		req.Candidates = append(req.Candidates, protocol.RouteCandidate{ID: id, Provider: "p", Model: "m"})
	}
	return req
}

func statusOf(p *Package, r *Router) RouterStatus {
	for _, s := range p.Status(nil).Routers {
		if s.Router == r.ID() {
			return s
		}
	}
	return RouterStatus{}
}

func strategyDecl(mut func(*StrategyDecl)) Decls {
	s := StrategyDecl{ID: "weekly", Title: "Weekly", Summary: "Paces the week."}
	if mut != nil {
		mut(&s)
	}
	return Decls{Strategies: []StrategyDecl{s}}
}

func modelDecl(mut func(*ModelDecl)) Decls {
	m := ModelDecl{ID: "auto", Title: "Auto", Summary: "Picks a model."}
	if mut != nil {
		mut(&m)
	}
	return Decls{Models: []ModelDecl{m}}
}

func quoted(n int) json.RawMessage {
	return json.RawMessage("\"" + strings.Repeat("a", n-2) + "\"")
}

func TestCheckRefusals(t *testing.T) {
	manyStrategies := Decls{}
	for i := range MaxStrategies + 1 {
		manyStrategies.Strategies = append(manyStrategies.Strategies, StrategyDecl{ID: fmt.Sprintf("s%d", i), Title: "T", Summary: "S"})
	}
	manyModels := Decls{}
	for i := range MaxModels + 1 {
		manyModels.Models = append(manyModels.Models, ModelDecl{ID: fmt.Sprintf("m%d", i), Title: "T", Summary: "S"})
	}
	long := func(n int) string { return strings.Repeat("x", n) }
	cases := []struct {
		name string
		d    Decls
		want string
	}{
		{"too many strategies", manyStrategies, "more than 16 strategies"},
		{"too many models", manyModels, "more than 16 virtual models"},
		{"strategy id empty", strategyDecl(func(s *StrategyDecl) { s.ID = "" }), "strategies[0]: id must be"},
		{"strategy id upper case", strategyDecl(func(s *StrategyDecl) { s.ID = "Weekly" }), "strategies[0]: id must be"},
		{"strategy id starts with a dash", strategyDecl(func(s *StrategyDecl) { s.ID = "-weekly" }), "strategies[0]: id must be"},
		{"strategy id has a dot", strategyDecl(func(s *StrategyDecl) { s.ID = "a.b" }), "strategies[0]: id must be"},
		{"strategy id has a slash", strategyDecl(func(s *StrategyDecl) { s.ID = "a/b" }), "strategies[0]: id must be"},
		{"strategy id of 65 characters", strategyDecl(func(s *StrategyDecl) { s.ID = long(65) }), "strategies[0]: id must be"},
		{"strategy id used twice", Decls{Strategies: []StrategyDecl{{ID: "a", Title: "T", Summary: "S"}, {ID: "a", Title: "T", Summary: "S"}}}, "strategies[1]: the id \"a\" is used twice"},
		{"model name empty", modelDecl(func(m *ModelDecl) { m.ID = "" }), "models[0]: id is the model's name"},
		{"model name upper case", modelDecl(func(m *ModelDecl) { m.ID = "Auto" }), "models[0]: id is the model's name"},
		{"model name with a slash", modelDecl(func(m *ModelDecl) { m.ID = "a/b" }), "models[0]: id is the model's name"},
		{"model name with a space", modelDecl(func(m *ModelDecl) { m.ID = "a b" }), "models[0]: id is the model's name"},
		{"model name of 65 characters", modelDecl(func(m *ModelDecl) { m.ID = long(65) }), "models[0]: id is the model's name"},
		{"model declared twice", Decls{Models: []ModelDecl{{ID: "auto", Title: "T", Summary: "S"}, {ID: "auto", Title: "T", Summary: "S"}}}, "models[1]: the model \"auto\" is declared twice"},
		{"strategy title empty", strategyDecl(func(s *StrategyDecl) { s.Title = "" }), "strategies[0]: title must be one line of 1 to 80 characters"},
		{"strategy title of 81 characters", strategyDecl(func(s *StrategyDecl) { s.Title = long(81) }), "strategies[0]: title must be one line of 1 to 80 characters"},
		{"strategy title on two lines", strategyDecl(func(s *StrategyDecl) { s.Title = "one\ntwo" }), "strategies[0]: title must be one line"},
		{"strategy summary empty", strategyDecl(func(s *StrategyDecl) { s.Summary = "" }), "strategies[0]: summary must be one line of 1 to 300 characters"},
		{"strategy summary of 301 characters", strategyDecl(func(s *StrategyDecl) { s.Summary = long(301) }), "strategies[0]: summary must be one line of 1 to 300 characters"},
		{"strategy summary with a tab", strategyDecl(func(s *StrategyDecl) { s.Summary = "a\tb" }), "strategies[0]: summary must be one line"},
		{"model title empty", modelDecl(func(m *ModelDecl) { m.Title = "" }), "models[0]: title must be one line of 1 to 80 characters"},
		{"model title on two lines", modelDecl(func(m *ModelDecl) { m.Title = "one\r\ntwo" }), "models[0]: title must be one line"},
		{"model summary on two lines", modelDecl(func(m *ModelDecl) { m.Summary = "one\ntwo" }), "models[0]: summary must be one line"},
		{"model summary empty", modelDecl(func(m *ModelDecl) { m.Summary = "" }), "models[0]: summary must be one line of 1 to 300 characters"},
		{"strategy budget 0", strategyDecl(func(s *StrategyDecl) { s.BudgetMS = ptr(0) }), "strategies[0]: budget_ms must be 1 to 2000"},
		{"strategy budget negative", strategyDecl(func(s *StrategyDecl) { s.BudgetMS = ptr(-5) }), "strategies[0]: budget_ms must be 1 to 2000"},
		{"strategy budget 2001", strategyDecl(func(s *StrategyDecl) { s.BudgetMS = ptr(2001) }), "strategies[0]: budget_ms must be 1 to 2000"},
		{"model budget 2001", modelDecl(func(m *ModelDecl) { m.BudgetMS = ptr(2001) }), "models[0]: budget_ms must be 1 to 2000"},
		{"model budget 0", modelDecl(func(m *ModelDecl) { m.BudgetMS = ptr(0) }), "models[0]: budget_ms must be 1 to 2000"},
		{"unknown needs", modelDecl(func(m *ModelDecl) { m.Needs = []string{"history"} }), "needs[0]: \"history\" is not something a virtual model can be sent"},
		{"unknown needs after a known one", modelDecl(func(m *ModelDecl) { m.Needs = []string{"prompt", "key"} }), "needs[1]: \"key\""},
		{"needs twice", modelDecl(func(m *ModelDecl) { m.Needs = []string{"prompt", "prompt"} }), "needs lists \"prompt\" twice"},
		{"fallback is the model itself", modelDecl(func(m *ModelDecl) { m.Fallback = "auto" }), "fallback names the virtual model itself"},
		{"fallback with a leading space", modelDecl(func(m *ModelDecl) { m.Fallback = " gpt" }), "fallback must be a model's name"},
		{"fallback with a control character", modelDecl(func(m *ModelDecl) { m.Fallback = "gp\nt" }), "fallback must be a model's name"},
		{"fallback of 257 characters", modelDecl(func(m *ModelDecl) { m.Fallback = long(257) }), "fallback must be a model's name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Check(c.d)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Check = %v, want an error containing %q", err, c.want)
			}
			if _, err := New("acme/x", "X", c.d, answer(protocol.RouteResult{})); err == nil {
				t.Errorf("New accepted declarations that Check refuses")
			}
		})
	}
}

func TestCheckAcceptsTheLimits(t *testing.T) {
	d := Decls{}
	for i := range MaxStrategies {
		d.Strategies = append(d.Strategies, StrategyDecl{ID: fmt.Sprintf("s%d", i), Title: strings.Repeat("t", 80), Summary: strings.Repeat("s", 300), BudgetMS: ptr(MaxBudgetMS)})
	}
	for i := range MaxModels {
		d.Models = append(d.Models, ModelDecl{ID: fmt.Sprintf("m%d.v-2_x", i), Title: "T", Summary: "S", BudgetMS: ptr(1), Needs: []string{NeedsPrompt}, Fallback: strings.Repeat("f", 256)})
	}
	if err := Check(d); err != nil {
		t.Fatalf("Check refused declarations at every limit: %v", err)
	}
	if err := Check(Decls{}); err != nil {
		t.Fatalf("Check refused empty declarations: %v", err)
	}
}

func TestUnknownKeysInContributesRoutingAreRefused(t *testing.T) {
	cases := []struct {
		name, json, want string
	}{
		{"routing level", `{"strategies":[],"bogus":1}`, "contributes.routing"},
		{"strategy level", `{"strategies":[{"id":"a","title":"T","summary":"S","bogus":1}]}`, "a strategy"},
		{"model level", `{"models":[{"id":"a","title":"T","summary":"S","bogus":1}]}`, "a virtual model"},
		{"second strategy", `{"strategies":[{"id":"a","title":"T","summary":"S"},{"id":"b","title":"T","summary":"S","budget":5}]}`, "a strategy"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var d Decls
			err := json.Unmarshal([]byte(c.json), &d)
			if err == nil || !strings.Contains(err.Error(), "unknown field") || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Unmarshal = %v, want an unknown field error naming %q", err, c.want)
			}
		})
	}

	var ok Decls
	good := `{"strategies":[{"id":"a","title":"T","summary":"S","budget_ms":50}],"models":[{"id":"m","title":"T","summary":"S","needs":["prompt"],"fallback":"gpt","budget_ms":60}]}`
	if err := json.Unmarshal([]byte(good), &ok); err != nil {
		t.Fatalf("Unmarshal of valid declarations: %v", err)
	}
	if len(ok.Strategies) != 1 || *ok.Strategies[0].BudgetMS != 50 || len(ok.Models) != 1 || ok.Models[0].Fallback != "gpt" || !slices.Equal(ok.Models[0].Needs, []string{"prompt"}) {
		t.Errorf("decoded %+v", ok)
	}
}

func TestOrderDropsUnknownAndRepeatedIDs(t *testing.T) {
	c := answer(protocol.RouteResult{Order: []string{"x", "b", "b", "y", "a", "b"}})
	p, r, _ := strategyPkg(t, c)
	order, valid, err := r.Order(context.Background(), candidates("a", "b", "c"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"b", "a"}) || valid != 0 {
		t.Fatalf("order = %v valid = %v, want [b a] and 0", order, valid)
	}
	if st := statusOf(p, r); st.Calls != 1 || st.Decided != 1 || st.Errors != 0 {
		t.Errorf("status = %+v", st)
	}
}

func TestOrderNamingNoCandidateIsAnError(t *testing.T) {
	c := answer(protocol.RouteResult{Order: []string{"x", "y"}})
	p, r, _ := strategyPkg(t, c)
	order, _, err := r.Order(context.Background(), candidates("a", "b"))
	if err == nil || !strings.Contains(err.Error(), "named none of the accounts") || order != nil {
		t.Fatalf("Order = %v, %v; want an error and no order", order, err)
	}
	st := statusOf(p, r)
	if st.Errors != 1 || st.Decided != 0 || st.Calls != 1 || !strings.Contains(st.LastError, "named none of the accounts") {
		t.Errorf("status = %+v, want 1 error, 0 decided, and last_error set", st)
	}

	c.answer = func(context.Context, time.Duration, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
		return protocol.RouteResult{}, nil
	}
	if _, _, err := r.Order(context.Background(), candidates("a", "b")); err == nil {
		t.Errorf("an empty order was accepted")
	}
	if st := statusOf(p, r); st.Errors != 2 {
		t.Errorf("errors = %d after an empty order, want 2", st.Errors)
	}
}

func TestOrderClampsValidMS(t *testing.T) {
	cases := []struct {
		valid int64
		want  time.Duration
	}{
		{-1, 0},
		{-9999, 0},
		{0, 0},
		{1, time.Millisecond},
		{1200, 1200 * time.Millisecond},
		{5000, 5 * time.Second},
		{5001, 5 * time.Second},
		{9_000_000, 5 * time.Second},
	}
	for _, c := range cases {
		t.Run(fmt.Sprint(c.valid), func(t *testing.T) {
			_, r, _ := strategyPkg(t, answer(protocol.RouteResult{Order: []string{"a"}, ValidMS: c.valid}))
			_, valid, err := r.Order(context.Background(), candidates("a", "b"))
			if err != nil || valid != c.want {
				t.Fatalf("valid = %v, %v; want %v", valid, err, c.want)
			}
		})
	}
}

func TestOrderRefusesAnAnswerWithTargetsOrState(t *testing.T) {
	cases := map[string]protocol.RouteResult{
		"targets": {Order: []string{"a"}, Targets: []string{"gpt"}},
		"state":   {Order: []string{"a"}, State: json.RawMessage(`{"k":1}`)},
	}
	for name, res := range cases {
		t.Run(name, func(t *testing.T) {
			p, r, _ := strategyPkg(t, answer(res))
			order, _, err := r.Order(context.Background(), candidates("a", "b"))
			if err == nil || !strings.Contains(err.Error(), "answered with targets or state") || order != nil {
				t.Fatalf("Order = %v, %v; want it refused", order, err)
			}
			if st := statusOf(p, r); st.Errors != 1 || st.Decided != 0 || st.LastError != err.Error() {
				t.Errorf("status = %+v", st)
			}
		})
	}
}

func TestCallCarriesTheRequestInfoOnTheContext(t *testing.T) {
	info := &contrib.Info{
		ID: "req-7", Entry: contrib.EntryGenerate, Format: "openai.chat", Model: "auto", Stream: true, Size: 321,
		Header: http.Header{"User-Agent": {"curl/9"}, "X-Team": {"blue", "red"}, "Authorization": {"Bearer secret-token"}, "X-Api-Key": {"secret-key"}},
	}
	want := protocol.HookRequest{ID: "req-7", Entry: "generate", Format: "openai.chat", Model: "auto", Stream: true, Client: "curl/9", Size: 321,
		Headers: map[string]string{"user-agent": "curl/9", "x-team": "blue, red"}}
	ctx := contrib.WithInfo(context.Background(), info)

	t.Run("strategy", func(t *testing.T) {
		c := answer(protocol.RouteResult{Order: []string{"a"}})
		_, r, _ := strategyPkg(t, c)
		req := candidates("a", "b")
		req.Request = protocol.HookRequest{ID: "spoofed"}
		if _, _, err := r.Order(ctx, req); err != nil {
			t.Fatal(err)
		}
		call := c.calls[0]
		if call.Kind != protocol.RouterStrategy || call.Router != "weekly" || call.Strategy == nil || call.Model != nil {
			t.Fatalf("call = %+v", call)
		}
		if !reflect.DeepEqual(call.Strategy.Request, want) {
			t.Errorf("request = %+v, want %+v", call.Strategy.Request, want)
		}
		if call.Strategy.Model != "m" || len(call.Strategy.Candidates) != 2 || c.budget[0] != DefaultBudgetMS*time.Millisecond {
			t.Errorf("call = %+v, budget %v", call.Strategy, c.budget[0])
		}
	})

	t.Run("virtual model", func(t *testing.T) {
		c := answer(protocol.RouteResult{Targets: []string{"gpt"}})
		_, r, _ := modelPkg(t, c)
		if _, _, err := r.Targets(ctx, protocol.RouteModelRequest{Model: "auto", Reason: protocol.RouteUser, Prompt: "hi"}); err != nil {
			t.Fatal(err)
		}
		call := c.calls[0]
		if call.Kind != protocol.RouterModel || call.Router != "auto" || call.Model == nil || call.Strategy != nil {
			t.Fatalf("call = %+v", call)
		}
		if !reflect.DeepEqual(call.Model.Request, want) {
			t.Errorf("request = %+v, want %+v", call.Model.Request, want)
		}
		if call.Model.Prompt != "hi" || call.Model.Model != "auto" {
			t.Errorf("call = %+v", call.Model)
		}
	})

	t.Run("no info on the context", func(t *testing.T) {
		c := answer(protocol.RouteResult{Order: []string{"a"}})
		_, r, _ := strategyPkg(t, c)
		req := candidates("a", "b")
		req.Request = protocol.HookRequest{ID: "spoofed"}
		if _, _, err := r.Order(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		if got := c.calls[0].Strategy.Request; !reflect.DeepEqual(got, protocol.HookRequest{}) {
			t.Errorf("request = %+v, want it empty", got)
		}
	})
}

func TestCallUsesTheDeclaredBudget(t *testing.T) {
	c := answer(protocol.RouteResult{Order: []string{"a"}})
	p, err := New("acme/pace", "", strategyDecl(func(s *StrategyDecl) { s.BudgetMS = ptr(50) }), c)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Strategies()[0].Order(context.Background(), candidates("a", "b")); err != nil {
		t.Fatal(err)
	}
	if c.budget[0] != 50*time.Millisecond {
		t.Errorf("budget = %v, want 50ms", c.budget[0])
	}
}

func TestTargetsRefusals(t *testing.T) {
	nine := []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8", "m9"}
	cases := []struct {
		name string
		res  protocol.RouteResult
		want string
	}{
		{"no targets", protocol.RouteResult{}, "named no model"},
		{"empty targets with state", protocol.RouteResult{State: json.RawMessage("1")}, "named no model"},
		{"nine targets", protocol.RouteResult{Targets: nine}, "named 9 models; at most 8"},
		{"state one byte over 16 KiB", protocol.RouteResult{Targets: []string{"m"}, State: quoted(protocol.MaxRouteState + 1)}, "state is 16385 bytes; at most 16384"},
		{"state that is not JSON", protocol.RouteResult{Targets: []string{"m"}, State: json.RawMessage("{nope")}, "state is not JSON"},
		{"empty target", protocol.RouteResult{Targets: []string{"m", ""}}, "not a model's name"},
		{"target with a trailing space", protocol.RouteResult{Targets: []string{"m "}}, "not a model's name"},
		{"target with a leading space", protocol.RouteResult{Targets: []string{" m"}}, "not a model's name"},
		{"target with a newline", protocol.RouteResult{Targets: []string{"m\nn"}}, "not a model's name"},
		{"target with a NUL", protocol.RouteResult{Targets: []string{"m\x00"}}, "not a model's name"},
		{"target with an escape", protocol.RouteResult{Targets: []string{"\x1bm"}}, "not a model's name"},
		{"answer with an order", protocol.RouteResult{Targets: []string{"m"}, Order: []string{"a"}}, "answered with an order"},
		{"answer with valid_ms", protocol.RouteResult{Targets: []string{"m"}, ValidMS: 10}, "answered with an order"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, r, _ := modelPkg(t, answer(c.res))
			targets, state, err := r.Targets(context.Background(), protocol.RouteModelRequest{Model: "auto", Reason: protocol.RouteUser})
			if err == nil || !strings.Contains(err.Error(), c.want) || targets != nil || state != nil {
				t.Fatalf("Targets = %v, %s, %v; want an error containing %q", targets, state, err, c.want)
			}
			st := statusOf(p, r)
			if st.Errors != 1 || st.Decided != 0 || st.Calls != 1 || st.LastError != err.Error() {
				t.Errorf("status = %+v, want 1 error, 0 decided and last_error %q", st, err)
			}
		})
	}
}

func TestTargetsAcceptsTheLimits(t *testing.T) {
	state := quoted(protocol.MaxRouteState)
	if len(state) != protocol.MaxRouteState {
		t.Fatalf("state is %d bytes", len(state))
	}
	eight := []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7", "gpt 4"}
	p, r, _ := modelPkg(t, answer(protocol.RouteResult{Targets: eight, State: state}))
	targets, got, err := r.Targets(context.Background(), protocol.RouteModelRequest{Model: "auto", Reason: protocol.RouteUser})
	if err != nil || !slices.Equal(targets, eight) || len(got) != protocol.MaxRouteState {
		t.Fatalf("Targets = %v, %d bytes, %v", targets, len(got), err)
	}
	if st := statusOf(p, r); st.Decided != 0 {
		t.Errorf("decided before the route engine accepted the targets: %+v", st)
	}
	r.Accepted()
	if st := statusOf(p, r); st.Decided != 1 || st.Errors != 0 {
		t.Errorf("status = %+v", st)
	}

	_, r, _ = modelPkg(t, answer(protocol.RouteResult{Targets: []string{"m"}}))
	targets, got, err = r.Targets(context.Background(), protocol.RouteModelRequest{Model: "auto"})
	if err != nil || !slices.Equal(targets, []string{"m"}) || len(got) != 0 {
		t.Errorf("Targets without state = %v, %q, %v", targets, got, err)
	}
}

func TestCallFailuresCountAndOpenTheBreaker(t *testing.T) {
	kinds := []struct {
		name string
		fail func() (protocol.RouteResult, *hooks.Error)
		stat func(RouterStatus) int64
	}{
		{"error in the result", func() (protocol.RouteResult, *hooks.Error) {
			return protocol.RouteResult{Error: "the table is on fire"}, nil
		}, func(s RouterStatus) int64 { return s.Errors }},
		{"timed out", func() (protocol.RouteResult, *hooks.Error) {
			return protocol.RouteResult{}, hooks.Errorf(hooks.TimedOut, "no answer in 200ms")
		}, func(s RouterStatus) int64 { return s.Timeouts }},
		{"failed", func() (protocol.RouteResult, *hooks.Error) {
			return protocol.RouteResult{}, hooks.Errorf(hooks.Failed, "connection reset")
		}, func(s RouterStatus) int64 { return s.Errors }},
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			c := &fakeCaller{answer: func(context.Context, time.Duration, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
				return k.fail()
			}}
			p, r, clk := strategyPkg(t, c)
			for i := range 4 {
				if _, _, err := r.Order(context.Background(), candidates("a", "b")); err == nil {
					t.Fatalf("call %d: no error", i+1)
				}
				clk.advance(time.Second)
				st := statusOf(p, r)
				if st.Breaker != hooks.BreakerClosed || st.Calls != int64(i+1) || k.stat(st) != int64(i+1) {
					t.Fatalf("after %d failures: %+v", i+1, st)
				}
			}
			if _, _, err := r.Order(context.Background(), candidates("a", "b")); err == nil {
				t.Fatal("the fifth call: no error")
			}
			st := statusOf(p, r)
			if st.Breaker != hooks.BreakerOpen || st.BreakerOpened != 1 || st.Calls != 5 || k.stat(st) != 5 || st.Skipped != 0 {
				t.Fatalf("after five failures within a minute: %+v", st)
			}
			if st.LastError == "" {
				t.Errorf("last_error is empty after failures")
			}

			_, _, err := r.Order(context.Background(), candidates("a", "b"))
			if err == nil || !strings.Contains(err.Error(), "stopped asking it") {
				t.Fatalf("the call with the breaker open: %v", err)
			}
			if len(c.calls) != 5 {
				t.Errorf("the caller got %d calls, want 5: the call with the breaker open must not reach it", len(c.calls))
			}
			if st := statusOf(p, r); st.Skipped != 1 || st.Calls != 5 || st.Breaker != hooks.BreakerOpen {
				t.Errorf("status with the breaker open: %+v", st)
			}
		})
	}
}

func TestBreakerClosesAfterASuccessfulTrial(t *testing.T) {
	healthy := false
	c := &fakeCaller{answer: func(context.Context, time.Duration, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
		if healthy {
			return protocol.RouteResult{Order: []string{"a"}}, nil
		}
		return protocol.RouteResult{}, hooks.Errorf(hooks.Failed, "down")
	}}
	p, r, clk := strategyPkg(t, c)
	for range 5 {
		_, _, _ = r.Order(context.Background(), candidates("a", "b"))
	}
	if st := statusOf(p, r); st.Breaker != hooks.BreakerOpen {
		t.Fatalf("breaker = %s, want open", st.Breaker)
	}
	clk.advance(29 * time.Second)
	if _, _, err := r.Order(context.Background(), candidates("a", "b")); err == nil || len(c.calls) != 5 {
		t.Fatalf("a call 29 s after the breaker opened reached the caller: %v, %d calls", err, len(c.calls))
	}
	healthy = true
	clk.advance(2 * time.Second)
	order, _, err := r.Order(context.Background(), candidates("a", "b"))
	if err != nil || !slices.Equal(order, []string{"a"}) || len(c.calls) != 6 {
		t.Fatalf("the trial call: %v, %v, %d calls", order, err, len(c.calls))
	}
	st := statusOf(p, r)
	if st.Breaker != hooks.BreakerClosed || st.BreakerOpened != 1 || st.Decided != 1 {
		t.Errorf("status after the trial: %+v", st)
	}
	if _, _, err := r.Order(context.Background(), candidates("a", "b")); err != nil || len(c.calls) != 7 {
		t.Errorf("a call after the breaker closed: %v, %d calls", err, len(c.calls))
	}
}

func TestFailuresSpreadOverMoreThanAMinuteDoNotOpenTheBreaker(t *testing.T) {
	c := failing(hooks.Errorf(hooks.Failed, "down"))
	p, r, clk := strategyPkg(t, c)
	for range 12 {
		_, _, _ = r.Order(context.Background(), candidates("a", "b"))
		clk.advance(20 * time.Second)
	}
	if st := statusOf(p, r); st.Breaker != hooks.BreakerClosed || st.BreakerOpened != 0 || st.Errors != 12 || st.Skipped != 0 {
		t.Errorf("status = %+v, want 12 errors and the breaker never opened", st)
	}
}

func TestOverloadsAndCancelledCallsNeverOpenTheBreaker(t *testing.T) {
	t.Run("overloaded", func(t *testing.T) {
		c := failing(hooks.Errorf(hooks.Overloaded, "all connections busy"))
		p, r, _ := strategyPkg(t, c)
		for range 12 {
			if _, _, err := r.Order(context.Background(), candidates("a", "b")); err == nil {
				t.Fatal("no error")
			}
		}
		st := statusOf(p, r)
		if st.Overloads != 12 || st.Calls != 12 || st.Errors != 0 || st.Timeouts != 0 || st.Breaker != hooks.BreakerClosed || st.BreakerOpened != 0 || st.Skipped != 0 {
			t.Errorf("status = %+v", st)
		}
		if len(c.calls) != 12 {
			t.Errorf("the caller got %d calls, want 12", len(c.calls))
		}
	})

	for _, kind := range []hooks.Failure{hooks.Failed, hooks.TimedOut} {
		t.Run(fmt.Sprintf("cancelled, failure kind %d", kind), func(t *testing.T) {
			c := failing(hooks.Errorf(kind, "context canceled"))
			p, r, _ := strategyPkg(t, c)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			for range 12 {
				if _, _, err := r.Order(ctx, candidates("a", "b")); err == nil {
					t.Fatal("no error")
				}
			}
			st := statusOf(p, r)
			if st.Calls != 12 || st.Errors != 0 || st.Timeouts != 0 || st.Breaker != hooks.BreakerClosed || st.BreakerOpened != 0 || st.Skipped != 0 {
				t.Errorf("status = %+v, want 12 calls and no failure counted", st)
			}
			if len(c.calls) != 12 {
				t.Errorf("the caller got %d calls, want 12", len(c.calls))
			}
		})
	}

	t.Run("overloads do not add to earlier failures", func(t *testing.T) {
		mode := hooks.Failed
		c := &fakeCaller{answer: func(context.Context, time.Duration, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
			return protocol.RouteResult{}, hooks.Errorf(mode, "x")
		}}
		p, r, _ := strategyPkg(t, c)
		for range 4 {
			_, _, _ = r.Order(context.Background(), candidates("a", "b"))
		}
		mode = hooks.Overloaded
		for range 10 {
			_, _, _ = r.Order(context.Background(), candidates("a", "b"))
		}
		if st := statusOf(p, r); st.Breaker != hooks.BreakerClosed || st.Errors != 4 || st.Overloads != 10 {
			t.Errorf("status = %+v", st)
		}
		mode = hooks.Failed
		_, _, _ = r.Order(context.Background(), candidates("a", "b"))
		if st := statusOf(p, r); st.Breaker != hooks.BreakerOpen {
			t.Errorf("the fifth real failure did not open the breaker: %+v", st)
		}
	})
}

func TestRefusedAnswersMoveTheBreakerToo(t *testing.T) {
	c := answer(protocol.RouteResult{Order: []string{"nobody"}})
	p, r, _ := strategyPkg(t, c)
	for range 5 {
		_, _, _ = r.Order(context.Background(), candidates("a", "b"))
	}
	if st := statusOf(p, r); st.Breaker != hooks.BreakerOpen || st.Errors != 5 || st.BreakerOpened != 1 {
		t.Errorf("status = %+v, want the breaker open after five refused orders", st)
	}
	if _, _, err := r.Order(context.Background(), candidates("a", "b")); err == nil || len(c.calls) != 5 {
		t.Errorf("the call with the breaker open: %v, %d calls", err, len(c.calls))
	}
}

func TestResultErrorIsClippedAndReported(t *testing.T) {
	long := strings.Repeat("é", 400)
	p, r, _ := strategyPkg(t, answer(protocol.RouteResult{Error: long}))
	_, _, err := r.Order(context.Background(), candidates("a", "b"))
	if err == nil || !strings.HasPrefix(err.Error(), strings.Repeat("é", 300)+"…") || len([]rune(err.Error())) != 301 {
		t.Fatalf("error = %.50q, want 300 runes and an ellipsis", err)
	}
	if st := statusOf(p, r); st.LastError != err.Error() || st.Errors != 1 {
		t.Errorf("status = %+v", st)
	}

	_, r, _ = strategyPkg(t, answer(protocol.RouteResult{Error: "short"}))
	if _, _, err := r.Order(context.Background(), candidates("a", "b")); err == nil || err.Error() != "short" {
		t.Errorf("error = %v, want it as the router wrote it", err)
	}
}

func TestStatusReportsCountersAndDeclarations(t *testing.T) {
	var next func() (protocol.RouteResult, *hooks.Error)
	c := &fakeCaller{answer: func(context.Context, time.Duration, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
		return next()
	}}
	d := Decls{
		Strategies: []StrategyDecl{{ID: "weekly", Title: "Weekly pacing", Summary: "S", BudgetMS: ptr(75)}},
		Models: []ModelDecl{
			{ID: "auto", Title: "Auto", Summary: "S", Needs: []string{NeedsPrompt}, Fallback: "gpt-fast", BudgetMS: ptr(900)},
			{ID: "plain", Title: "Plain", Summary: "S"},
		},
	}
	p, err := New("acme/pack", "Acme pack", d, c)
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: epoch}
	p.now = clk.now
	p.Pool = func() (int, int, int) { return 4, 3, 1 }
	weekly, auto, plain := p.Strategies()[0], p.Models()[0], p.Models()[1]

	next = func() (protocol.RouteResult, *hooks.Error) { return protocol.RouteResult{Order: []string{"a"}}, nil }
	for range 3 {
		if _, _, err := weekly.Order(context.Background(), candidates("a", "b")); err != nil {
			t.Fatal(err)
		}
	}
	next = func() (protocol.RouteResult, *hooks.Error) {
		return protocol.RouteResult{}, hooks.Errorf(hooks.TimedOut, "too slow")
	}
	_, _, _ = weekly.Order(context.Background(), candidates("a", "b"))
	next = func() (protocol.RouteResult, *hooks.Error) {
		return protocol.RouteResult{}, hooks.Errorf(hooks.Overloaded, "busy")
	}
	_, _, _ = weekly.Order(context.Background(), candidates("a", "b"))
	next = func() (protocol.RouteResult, *hooks.Error) { return protocol.RouteResult{Error: "bad day"}, nil }
	_, _, _ = weekly.Order(context.Background(), candidates("a", "b"))
	weekly.Fallback("")
	weekly.Fallback("its order named none of the accounts it was given")

	next = func() (protocol.RouteResult, *hooks.Error) { return protocol.RouteResult{Targets: []string{"m"}}, nil }
	if _, _, err := auto.Targets(context.Background(), protocol.RouteModelRequest{Model: "auto"}); err != nil {
		t.Fatal(err)
	}
	auto.Rejected("it named \"zzz\", which no account serves")
	auto.Fallback("")

	st := p.Status(func(r *Router) (bool, string) {
		switch r {
		case weekly:
			return true, ""
		case plain:
			return false, "acme/other declares a virtual model of the same name"
		}
		return true, ""
	})
	if st.Package != "acme/pack" || st.Connections != 4 || st.Idle != 3 || st.Waiting != 1 || len(st.Routers) != 3 {
		t.Fatalf("package status = %+v", st)
	}
	byID := map[string]RouterStatus{}
	for _, r := range st.Routers {
		byID[r.Router] = r
	}

	w := byID["weekly"]
	if w.Kind != protocol.RouterStrategy || w.Title != "Weekly pacing" || w.BudgetMS != 75 || w.Calls != 6 || w.Decided != 3 || w.Timeouts != 1 ||
		w.Overloads != 1 || w.Errors != 1 || w.Fallbacks != 2 || w.Skipped != 0 || w.LastError != "its order named none of the accounts it was given" ||
		!w.InUse || w.Shadowed != "" || w.ReadsPrompt || w.Fallback != "" || w.Breaker != hooks.BreakerClosed {
		t.Errorf("weekly = %+v", w)
	}
	a := byID["auto"]
	if a.Kind != protocol.RouterModel || a.BudgetMS != 900 || a.Calls != 1 || a.Decided != 0 || a.Fallbacks != 1 || a.Errors != 1 || !a.ReadsPrompt || a.Fallback != "gpt-fast" ||
		!a.InUse || a.Shadowed != "" || a.LastError != "it named \"zzz\", which no account serves" {
		t.Errorf("auto = %+v", a)
	}
	pl := byID["plain"]
	if pl.Kind != protocol.RouterModel || pl.BudgetMS != DefaultBudgetMS || pl.Calls != 0 || pl.InUse || pl.Shadowed != "acme/other declares a virtual model of the same name" ||
		pl.ReadsPrompt || pl.Fallback != "" || pl.LastError != "" || pl.Breaker != hooks.BreakerClosed {
		t.Errorf("plain = %+v", pl)
	}
	if st.Routers[0].Router != "weekly" || st.Routers[1].Router != "auto" || st.Routers[2].Router != "plain" {
		t.Errorf("order of routers = %v, want strategies first, then models in declaration order", []string{st.Routers[0].Router, st.Routers[1].Router, st.Routers[2].Router})
	}

	for _, r := range p.Status(nil).Routers {
		if r.InUse || r.Shadowed != "" {
			t.Errorf("%s: in_use %v shadowed %q without a callback", r.Router, r.InUse, r.Shadowed)
		}
	}
}

func TestStatusOfAPackageWithNoRouters(t *testing.T) {
	p, err := New("acme/none", "", Decls{}, answer(protocol.RouteResult{}))
	if err != nil {
		t.Fatal(err)
	}
	st := p.Status(nil)
	if st.Routers == nil || len(st.Routers) != 0 || st.Connections != 0 {
		t.Errorf("status = %+v, want an empty, non-nil router list", st)
	}
	raw, _ := json.Marshal(st)
	if !strings.Contains(string(raw), `"routers":[]`) {
		t.Errorf("status JSON = %s, want routers as []", raw)
	}
}

func TestRouterNames(t *testing.T) {
	p, r, _ := strategyPkg(t, answer(protocol.RouteResult{}))
	if r.Name() != "acme/pace/weekly" || r.Package() != "acme/pace" || r.PackageTitle() != "Acme pace" || r.Title() != "Weekly" {
		t.Errorf("router = %s %s %s %s", r.Name(), r.Package(), r.PackageTitle(), r.Title())
	}
	p.Title = ""
	if r.PackageTitle() != "acme/pace" {
		t.Errorf("PackageTitle without a title = %q, want the package ID", r.PackageTitle())
	}
	if len(p.Models()) != 0 {
		t.Errorf("a strategy package lists virtual models")
	}
}

func TestAnErrorAnsweredAtTheBudgetCountsAsATimeout(t *testing.T) {
	c := &fakeCaller{answer: func(_ context.Context, budget time.Duration, _ protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
		time.Sleep(budget)
		return protocol.RouteResult{Error: "context deadline exceeded"}, nil
	}}
	p, r, _ := strategyPkg(t, c)
	r.budget = 5 * time.Millisecond
	if _, _, err := r.Order(context.Background(), protocol.RouteStrategyRequest{Candidates: []protocol.RouteCandidate{{ID: "a"}, {ID: "b"}}}); err == nil {
		t.Fatal("no error")
	}
	st := p.Status(nil).Routers[0]
	if st.Timeouts != 1 || st.Errors != 0 {
		t.Errorf("timeouts %d errors %d, want 1 and 0", st.Timeouts, st.Errors)
	}
}

func TestAPausedRouterKeepsItsRealLastFailure(t *testing.T) {
	p, r, _ := strategyPkg(t, failing(hooks.Errorf(hooks.TimedOut, "it did not answer within 200ms")))
	req := protocol.RouteStrategyRequest{Candidates: []protocol.RouteCandidate{{ID: "a"}, {ID: "b"}}}
	for range 6 {
		_, _, _ = r.Order(context.Background(), req)
	}
	st := p.Status(nil).Routers[0]
	if st.Skipped != 1 || st.Breaker != hooks.BreakerOpen || st.LastError != "it did not answer within 200ms" {
		t.Errorf("skipped %d breaker %s last %q", st.Skipped, st.Breaker, st.LastError)
	}
}

func TestClipKeepsTheFirstCharacters(t *testing.T) {
	long := strings.Repeat("é", 1<<20)
	got := clip(long)
	if utf8.RuneCountInString(got) != 301 || !strings.HasSuffix(got, "…") || !strings.HasPrefix(long, strings.TrimSuffix(got, "…")) {
		t.Errorf("clip gave %d characters", utf8.RuneCountInString(got))
	}
	if clip("short") != "short" {
		t.Error("a short text changed")
	}
}

func TestPreviewsChangeNothingCoreKeeps(t *testing.T) {
	info := &contrib.Info{ID: "req-7", Entry: contrib.EntryGenerate, Format: "openai.chat", Model: "auto", Header: http.Header{"User-Agent": {"curl/9"}}}
	ctx := contrib.WithInfo(context.Background(), info)
	results := []struct {
		name   string
		answer func(protocol.RouteCall) (protocol.RouteResult, *hooks.Error)
		ok     bool
	}{
		{"an answer", func(call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
			if call.Strategy != nil {
				return protocol.RouteResult{Order: []string{"b", "a"}}, nil
			}
			return protocol.RouteResult{Targets: []string{"gpt"}}, nil
		}, true},
		{"an error in the result", func(protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
			return protocol.RouteResult{Error: "the table is on fire"}, nil
		}, false},
		{"a timeout", func(protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
			return protocol.RouteResult{}, hooks.Errorf(hooks.TimedOut, "no answer in 200ms")
		}, false},
		{"an answer with nothing core sent", func(protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
			return protocol.RouteResult{Order: []string{"z"}, Targets: []string{" "}}, nil
		}, false},
	}
	for _, res := range results {
		t.Run(res.name, func(t *testing.T) {
			c := &fakeCaller{answer: func(_ context.Context, _ time.Duration, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
				return res.answer(call)
			}}
			for _, kind := range []string{protocol.RouterStrategy, protocol.RouterModel} {
				var p *Package
				var ask func() error
				if kind == protocol.RouterStrategy {
					pkg, r, _ := strategyPkg(t, c)
					p = pkg
					ask = func() error {
						req := candidates("a", "b")
						req.Request = protocol.HookRequest{ID: "spoofed"}
						order, err := r.PreviewOrder(ctx, req)
						if err == nil && !slices.Equal(order, []string{"b", "a"}) {
							t.Errorf("order %v", order)
						}
						return err
					}
				} else {
					pkg, r, _ := modelPkg(t, c)
					p = pkg
					ask = func() error {
						targets, err := r.PreviewTargets(ctx, protocol.RouteModelRequest{Model: "auto", Reason: protocol.RouteUser, Prompt: "hi", Request: protocol.HookRequest{ID: "spoofed"}})
						if err == nil && !slices.Equal(targets, []string{"gpt"}) {
							t.Errorf("targets %v", targets)
						}
						return err
					}
				}
				c.calls = nil
				if err := ask(); !errors.Is(err, errNoPreview) || len(c.calls) != 0 {
					t.Fatalf("%s: a program that answers no previews: %v, %d calls", kind, err, len(c.calls))
				}
				p.Previews = func() bool { return true }
				before := statusOf(p, p.all[0])
				for range 6 {
					if err := ask(); (err == nil) != res.ok {
						t.Fatalf("%s: %v", kind, err)
					}
				}
				if after := statusOf(p, p.all[0]); !reflect.DeepEqual(before, after) {
					t.Errorf("%s: previews changed the status: %+v, then %+v", kind, before, after)
				}
				if len(c.calls) != 6 {
					t.Fatalf("%s: %d calls, want 6", kind, len(c.calls))
				}
				call := c.calls[0]
				if !call.Preview || call.Kind != kind {
					t.Errorf("%s: call %+v", kind, call)
				}
				if s := call.Strategy; s != nil && !reflect.DeepEqual(s.Request, protocol.HookRequest{}) {
					t.Errorf("a strategy's preview carries the request %+v", s.Request)
				}
				if m := call.Model; m != nil && (!reflect.DeepEqual(m.Request, protocol.HookRequest{}) || m.Prompt != "") {
					t.Errorf("a virtual model's preview carries the request %+v and prompt %q", m.Request, m.Prompt)
				}
			}
		})
	}
}

func TestPreviewsAreNotSentWhileTheBreakerIsOpen(t *testing.T) {
	c := answer(protocol.RouteResult{Error: "down"})
	p, r, _ := strategyPkg(t, c)
	p.Previews = func() bool { return true }
	for range breaker.Failures {
		_, _, _ = r.Order(context.Background(), candidates("a", "b"))
	}
	before := statusOf(p, r)
	if _, err := r.PreviewOrder(context.Background(), candidates("a", "b")); err == nil || len(c.calls) != breaker.Failures {
		t.Fatalf("preview with the breaker open: %v, %d calls", err, len(c.calls))
	}
	if after := statusOf(p, r); !reflect.DeepEqual(before, after) {
		t.Errorf("status %+v, then %+v", before, after)
	}
}
