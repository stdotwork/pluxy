package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

func (h *hookConn) sendRoute(call protocol.RouteCall) string {
	h.t.Helper()
	h.n++
	call.Type, call.ID = protocol.TypeRouteCall, "h-"+strconv.Itoa(h.n)
	if err := protocol.WriteFrame(h.conn, call); err != nil {
		h.t.Fatal(err)
	}
	return call.ID
}

func (h *hookConn) routeResult() (protocol.RouteResult, error) {
	h.t.Helper()
	_ = h.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer h.conn.SetReadDeadline(time.Time{})
	var res protocol.RouteResult
	err := protocol.ReadFrame(h.conn, &res)
	return res, err
}

func (h *hookConn) route(call protocol.RouteCall) protocol.RouteResult {
	h.t.Helper()
	id := h.sendRoute(call)
	res, err := h.routeResult()
	if err != nil {
		h.t.Fatalf("reading the result of %s: %v", id, err)
	}
	if res.Type != protocol.TypeRouteResult || res.ID != id {
		h.t.Fatalf("result %+v, want a %s frame for %s", res, protocol.TypeRouteResult, id)
	}
	return res
}

func strategyCall(router string) protocol.RouteCall {
	return protocol.RouteCall{Router: router, Kind: protocol.RouterStrategy, BudgetMS: 5000, Strategy: &protocol.RouteStrategyRequest{
		Model: "m", Reason: protocol.RouteFirst, Request: protocol.HookRequest{ID: "r-1"},
		Candidates: []protocol.RouteCandidate{{ID: "a"}, {ID: "b"}},
	}}
}

func modelCall(router string) protocol.RouteCall {
	return protocol.RouteCall{Router: router, Kind: protocol.RouterModel, BudgetMS: 5000, Model: &protocol.RouteModelRequest{
		Model: router, Reason: protocol.RouteUser, Request: protocol.HookRequest{ID: "r-1"},
	}}
}

func routeExt(strategies map[string]StrategyHandler, models map[string]VirtualModelHandler) Extension {
	return Extension{ID: "test/sdk", Version: "0.0.0", Strategies: strategies, VirtualModels: models}
}

func noStrategy(context.Context, *StrategyCall) (*StrategyResult, error) {
	return &StrategyResult{Order: []string{"a"}}, nil
}

func noModel(context.Context, *VirtualModelCall) (*VirtualModelResult, error) {
	return &VirtualModelResult{Targets: []string{"m"}}, nil
}

func describedOperations(t *testing.T, ext Extension) []string {
	t.Helper()
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "d-1", Op: protocol.OpDescribe}); err != nil {
		t.Fatal(err)
	}
	var reply protocol.Reply
	if err := protocol.ReadFrame(conn, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Info == nil || reply.Info.ProtocolMinor < protocol.RouteMinor {
		t.Fatalf("describe says %+v; want protocol minor %d or more", reply.Info, protocol.RouteMinor)
	}
	return reply.Info.Operations
}

func TestRoutersAreListedAsOperations(t *testing.T) {
	hooks := map[string]HookHandler{"a": func(context.Context, *HookCall) (*HookResult, error) { return Continue(), nil }}
	for _, tc := range []struct {
		name         string
		ext          Extension
		hook, route  bool
		hookOccurred int
	}{
		{"nothing", routeExt(nil, nil), false, false, 0},
		{"empty maps", routeExt(map[string]StrategyHandler{}, map[string]VirtualModelHandler{}), false, false, 0},
		{"a strategy", routeExt(map[string]StrategyHandler{"s": noStrategy}, nil), true, true, 1},
		{"a virtual model", routeExt(nil, map[string]VirtualModelHandler{"m": noModel}), true, true, 1},
		{"hooks and a strategy", Extension{ID: "test/sdk", Version: "0.0.0", Hooks: hooks, Strategies: map[string]StrategyHandler{"s": noStrategy}}, true, true, 1},
		{"hooks only", hookExt(hooks), true, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := describedOperations(t, tc.ext)
			if slices.Contains(ops, protocol.OpHook) != tc.hook || slices.Contains(ops, protocol.OpRoute) != tc.route {
				t.Errorf("operations %v; want hook %v and route %v", ops, tc.hook, tc.route)
			}
			n := 0
			for _, op := range ops {
				if op == protocol.OpHook {
					n++
				}
			}
			if n != tc.hookOccurred {
				t.Errorf("operations %v list %s %d times, want %d", ops, protocol.OpHook, n, tc.hookOccurred)
			}
		})
	}
}

func TestExtensionWithoutRoutersOrHooksRefusesHookConnections(t *testing.T) {
	socket, _, _ := startServe(t, routeExt(nil, nil))
	h := openHook(t, socket)
	var reply protocol.Reply
	if err := protocol.ReadFrame(h.conn, &reply); err != nil || reply.Error == nil {
		t.Fatalf("reply %+v, error %v; want an unknown-operation error", reply, err)
	}
}

func TestStrategyRoundTrip(t *testing.T) {
	gotc := make(chan StrategyCall, 1)
	ext := routeExt(map[string]StrategyHandler{"spread": func(_ context.Context, call *StrategyCall) (*StrategyResult, error) {
		gotc <- *call
		ids := make([]string, 0, len(call.Candidates))
		for _, c := range call.Candidates {
			ids = append(ids, c.ID)
		}
		slices.Reverse(ids)
		return &StrategyResult{Order: ids, Valid: 1500 * time.Millisecond}, nil
	}}, nil)
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	twelve := 12.0
	call := strategyCall("spread")
	call.Strategy.Reason = protocol.RouteRetry
	call.Strategy.Failed = &protocol.RouteFailure{Model: "m", Account: "a", Code: "rate_limit", Message: "slow down"}
	call.Strategy.Request = protocol.HookRequest{ID: "r-9", Entry: "generate", Format: "openai.chat", Model: "m", Stream: true, Client: "tool/1"}
	call.Strategy.Candidates = []protocol.RouteCandidate{
		{ID: "a", Provider: "p/x", Kind: "oauth", Model: "m-up", Priority: 1, Weight: 2, Active: 3,
			Plan: "pro", PlanTier: "t", QuotaAt: 100, Limits: []protocol.QuotaLimit{{ID: "weekly", UsedPercent: &twelve}}},
		{ID: "b", Provider: "p/y", Model: "m"},
		{ID: "c", Provider: "p/y", Model: "m"},
	}
	res := h.route(call)
	if res.Error != "" || !slices.Equal(res.Order, []string{"c", "b", "a"}) || res.ValidMS != 1500 || len(res.Targets) != 0 || len(res.State) != 0 {
		t.Errorf("result %+v", res)
	}
	got := <-gotc
	if got.ID != "h-1" || got.Strategy != "spread" || got.Model != "m" || got.Reason != protocol.RouteRetry || got.BudgetMS != 5000 ||
		got.Failed == nil || got.Failed.Code != "rate_limit" || got.Failed.Account != "a" || got.Request.ID != "r-9" || !got.Request.Stream ||
		len(got.Candidates) != 3 || got.Candidates[0].Active != 3 || got.Candidates[0].Plan != "pro" || len(got.Candidates[0].Limits) != 1 || *got.Candidates[0].Limits[0].UsedPercent != 12 {
		t.Errorf("the handler got %+v", got)
	}
}

func TestVirtualModelRoundTrip(t *testing.T) {
	gotc := make(chan VirtualModelCall, 1)
	ext := routeExt(nil, map[string]VirtualModelHandler{"auto": func(_ context.Context, call *VirtualModelCall) (*VirtualModelResult, error) {
		gotc <- *call
		return &VirtualModelResult{Targets: []string{"big", "small"}, State: json.RawMessage(`{"model":"big"}`)}, nil
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	call := modelCall("auto")
	call.Model.Reason = protocol.RouteContinuation
	call.Model.Previous = "small"
	call.Model.State = json.RawMessage(`{"model":"small"}`)
	call.Model.Prompt = "plan the move"
	call.Model.Failed = &protocol.RouteFailure{Model: "small", Code: "overloaded"}
	res := h.route(call)
	if res.Error != "" || !slices.Equal(res.Targets, []string{"big", "small"}) || string(res.State) != `{"model":"big"}` || len(res.Order) != 0 || res.ValidMS != 0 {
		t.Errorf("result %+v", res)
	}
	got := <-gotc
	if got.ID != "h-1" || got.Model != "auto" || got.Reason != protocol.RouteContinuation || got.Previous != "small" || string(got.State) != `{"model":"small"}` ||
		got.Prompt != "plan the move" || got.BudgetMS != 5000 || got.Failed == nil || got.Failed.Code != "overloaded" || got.Request.ID != "r-1" {
		t.Errorf("the handler got %+v", got)
	}
}

func TestHookAndRouteCallsShareAConnection(t *testing.T) {
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Hooks: map[string]HookHandler{"echo": func(_ context.Context, call *HookCall) (*HookResult, error) {
			return Refuse(400, call.ID, call.Request.ID), nil
		}},
		Strategies: map[string]StrategyHandler{"s": func(_ context.Context, call *StrategyCall) (*StrategyResult, error) {
			return &StrategyResult{Order: []string{call.ID}}, nil
		}},
		VirtualModels: map[string]VirtualModelHandler{"m": func(_ context.Context, call *VirtualModelCall) (*VirtualModelResult, error) {
			return &VirtualModelResult{Targets: []string{call.ID}}, nil
		}},
	}
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	for i := 1; i <= 30; i += 3 {
		hres, _ := h.call(protocol.HookCall{Hook: "echo", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate, Request: protocol.HookRequest{ID: "r"}}, nil)
		if hres.Code != "h-"+strconv.Itoa(i) {
			t.Fatalf("hook call %d: result %+v", i, hres)
		}
		if sres := h.route(strategyCall("s")); !slices.Equal(sres.Order, []string{"h-" + strconv.Itoa(i+1)}) {
			t.Fatalf("strategy call %d: result %+v", i+1, sres)
		}
		if mres := h.route(modelCall("m")); !slices.Equal(mres.Targets, []string{"h-" + strconv.Itoa(i+2)}) {
			t.Fatalf("model call %d: result %+v", i+2, mres)
		}
	}
}

func TestRouteFailuresAreAnsweredAndTheConnectionStaysOpen(t *testing.T) {
	ext := routeExt(
		map[string]StrategyHandler{
			"fails":    func(context.Context, *StrategyCall) (*StrategyResult, error) { return nil, errors.New("it broke") },
			"panics":   func(context.Context, *StrategyCall) (*StrategyResult, error) { panic("boom") },
			"nothing":  func(context.Context, *StrategyCall) (*StrategyResult, error) { return nil, nil },
			"ok":       noStrategy,
			"bad-kind": noStrategy,
		},
		map[string]VirtualModelHandler{
			"fails": func(context.Context, *VirtualModelCall) (*VirtualModelResult, error) {
				return nil, errors.New("it broke")
			},
			"panics":  func(context.Context, *VirtualModelCall) (*VirtualModelResult, error) { panic("boom") },
			"nothing": func(context.Context, *VirtualModelCall) (*VirtualModelResult, error) { return nil, nil },
			"big": func(context.Context, *VirtualModelCall) (*VirtualModelResult, error) {
				return &VirtualModelResult{Targets: []string{"m"}, State: json.RawMessage(`"` + strings.Repeat("x", protocol.MaxRouteState) + `"`)}, nil
			},
			"not-json": func(context.Context, *VirtualModelCall) (*VirtualModelResult, error) {
				return &VirtualModelResult{Targets: []string{"m"}, State: json.RawMessage(`{oops`)}, nil
			},
			"ok": noModel,
		},
	)
	log := captureHookLog(t)
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	wrongKind := strategyCall("bad-kind")
	wrongKind.Strategy = nil
	for _, tc := range []struct {
		name string
		call protocol.RouteCall
		want string
	}{
		{"a strategy's error", strategyCall("fails"), "it broke"},
		{"a strategy's panic", strategyCall("panics"), "the handler panicked: boom"},
		{"a strategy's nil result", strategyCall("nothing"), "the handler returned no result"},
		{"an unknown strategy", strategyCall("other"), `no handler for strategy "other"`},
		{"a model's error", modelCall("fails"), "it broke"},
		{"a model's panic", modelCall("panics"), "the handler panicked: boom"},
		{"a model's nil result", modelCall("nothing"), "the handler returned no result"},
		{"an unknown model", modelCall("other"), `no handler for virtual model "other"`},
		{"state over the limit", modelCall("big"), "over the 16384-byte limit"},
		{"state that is not JSON", modelCall("not-json"), "state is not JSON"},
		{"a strategy call without its request", wrongKind, "has no matching request"},
		{"a model name used as a strategy", func() protocol.RouteCall { c := strategyCall("big"); return c }(), `no handler for strategy "big"`},
	} {
		res := h.route(tc.call)
		if !strings.Contains(res.Error, tc.want) || len(res.Order) != 0 || len(res.Targets) != 0 || len(res.State) != 0 || res.ValidMS != 0 {
			t.Errorf("%s: result %+v, want the error %q alone", tc.name, res, tc.want)
		}
		if ok := h.route(strategyCall("ok")); ok.Error != "" || !slices.Equal(ok.Order, []string{"a"}) {
			t.Fatalf("after %s the connection answered %+v", tc.name, ok)
		}
	}
	if log.String() != "" {
		t.Errorf("route errors logged %q", log.String())
	}
}

func TestStrategyValidIsCapped(t *testing.T) {
	var valid time.Duration
	ext := routeExt(map[string]StrategyHandler{"s": func(context.Context, *StrategyCall) (*StrategyResult, error) {
		return &StrategyResult{Order: []string{"a"}, Valid: valid}, nil
	}}, nil)
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	for _, tc := range []struct {
		valid time.Duration
		want  int64
	}{
		{0, 0},
		{-time.Second, 0},
		{time.Second, 1000},
		{protocol.MaxRouteValidMS * time.Millisecond, protocol.MaxRouteValidMS},
		{time.Hour, protocol.MaxRouteValidMS},
	} {
		valid = tc.valid
		if res := h.route(strategyCall("s")); res.Error != "" || res.ValidMS != tc.want {
			t.Errorf("valid %v: result %+v, want valid_ms %d", tc.valid, res, tc.want)
		}
	}
}

func TestRouteStateAtTheLimitIsKept(t *testing.T) {
	state := json.RawMessage(`"` + strings.Repeat("x", protocol.MaxRouteState-2) + `"`)
	ext := routeExt(nil, map[string]VirtualModelHandler{"m": func(context.Context, *VirtualModelCall) (*VirtualModelResult, error) {
		return &VirtualModelResult{Targets: []string{"m"}, State: state}, nil
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	if res := h.route(modelCall("m")); res.Error != "" || len(res.State) != protocol.MaxRouteState {
		t.Errorf("result with error %q and a %d-byte state, want the state kept", res.Error, len(res.State))
	}
}

func TestRouteContextEndsAtTheCallsBudget(t *testing.T) {
	leftc := make(chan time.Duration, 1)
	ext := routeExt(map[string]StrategyHandler{"slow": func(ctx context.Context, call *StrategyCall) (*StrategyResult, error) {
		dl, ok := ctx.Deadline()
		if !ok {
			return nil, errors.New("no deadline")
		}
		leftc <- time.Until(dl)
		<-ctx.Done()
		return nil, ctx.Err()
	}}, map[string]VirtualModelHandler{"slow": func(ctx context.Context, call *VirtualModelCall) (*VirtualModelResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	for _, call := range []protocol.RouteCall{strategyCall("slow"), modelCall("slow")} {
		call.BudgetMS = 150
		start := time.Now()
		res := h.route(call)
		if took := time.Since(start); took < 140*time.Millisecond || took > 3*time.Second {
			t.Errorf("%s: the handler ended after %v, want about 150ms", call.Kind, took)
		}
		if !strings.Contains(res.Error, "context deadline exceeded") {
			t.Errorf("%s: result %+v, want the deadline as its error", call.Kind, res)
		}
	}
	if left := <-leftc; left <= 0 || left > 150*time.Millisecond {
		t.Errorf("the deadline was %v from the handler's start, want at most 150ms", left)
	}
	last := strategyCall("slow")
	last.BudgetMS = 50
	if res := h.route(last); !strings.Contains(res.Error, "context deadline exceeded") {
		t.Errorf("the connection answered %+v to a call after the deadline", res)
	}
}

func TestRouteContextEndsWhenTheConnectionCloses(t *testing.T) {
	started, ended := make(chan struct{}), make(chan error, 1)
	ext := routeExt(nil, map[string]VirtualModelHandler{"wait": func(ctx context.Context, call *VirtualModelCall) (*VirtualModelResult, error) {
		close(started)
		<-ctx.Done()
		ended <- ctx.Err()
		return nil, ctx.Err()
	}})
	log := captureHookLog(t)
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	call := modelCall("wait")
	call.BudgetMS = 60000
	h.sendRoute(call)
	<-started
	h.conn.Close()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ctx.Err() = %v, want canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the handler's context did not end when core closed the connection")
	}
	time.Sleep(50 * time.Millisecond)
	if log.String() != "" {
		t.Errorf("a closed connection logged %q", log.String())
	}
}

func TestRouteConnectionRejectsMalformedFrames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(t *testing.T, conn net.Conn)
	}{
		{"a frame of an unknown type", func(t *testing.T, conn net.Conn) {
			if err := protocol.WriteFrame(conn, map[string]string{"type": "route.other", "id": "x"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"a route call whose fields have the wrong types", func(t *testing.T, conn net.Conn) {
			if err := protocol.WriteFrame(conn, map[string]any{"type": protocol.TypeRouteCall, "id": "x", "budget_ms": "soon"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"a frame that is not an object", func(t *testing.T, conn net.Conn) {
			if err := protocol.WriteFrame(conn, []int{1}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captureHookLog(t)
			socket, _, _ := startServe(t, routeExt(map[string]StrategyHandler{"s": noStrategy}, nil))
			h := openHook(t, socket)
			tc.write(t, h.conn)
			h.wantClosed()
		})
	}
}

func TestHookCallForAnExtensionWithOnlyRoutersClosesTheConnection(t *testing.T) {
	log := captureHookLog(t)
	socket, _, _ := startServe(t, routeExt(map[string]StrategyHandler{"s": noStrategy}, nil))
	h := openHook(t, socket)
	h.send(protocol.HookCall{Hook: "gate", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate}, nil)
	h.wantClosed()
	if !strings.Contains(log.String(), `hook gate: no handler for hook "gate"`) {
		t.Errorf("log %q", log.String())
	}
}

func TestPreviewsReachTheHandlers(t *testing.T) {
	strategies, models := make(chan bool, 2), make(chan bool, 2)
	ext := routeExt(map[string]StrategyHandler{"spread": func(_ context.Context, call *StrategyCall) (*StrategyResult, error) {
		strategies <- call.Preview
		return &StrategyResult{Order: []string{call.Candidates[0].ID}}, nil
	}}, map[string]VirtualModelHandler{"auto": func(_ context.Context, call *VirtualModelCall) (*VirtualModelResult, error) {
		models <- call.Preview
		return &VirtualModelResult{Targets: []string{"big"}}, nil
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	for _, preview := range []bool{true, false} {
		s, m := strategyCall("spread"), modelCall("auto")
		s.Preview, m.Preview = preview, preview
		if res := h.route(s); res.Error != "" {
			t.Fatalf("strategy: %+v", res)
		}
		if res := h.route(m); res.Error != "" {
			t.Fatalf("virtual model: %+v", res)
		}
		if got := <-strategies; got != preview {
			t.Errorf("the strategy's handler got Preview %v, want %v", got, preview)
		}
		if got := <-models; got != preview {
			t.Errorf("the virtual model's handler got Preview %v, want %v", got, preview)
		}
	}
}
