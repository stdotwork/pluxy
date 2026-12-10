package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/routers"
	"github.com/stdotwork/pluxy/next/protocol"
)

const routePrompt = "Say hello."

func (k *kit) routes(t *testing.T) {
	decls := k.manifest.Contributions().Routing
	if decls.Empty() {
		t.Skip("the manifest declares no routing strategies or virtual models")
	}
	ext := k.start(t)
	info := ext.Info()
	if !host.ServesRoutes(info) {
		t.Fatalf("the manifest declares routing, so describe must list %q and %q and report protocol 0.%d or later; it lists %v and reports 0.%d", protocol.OpHook, protocol.OpRoute, protocol.RouteMinor, info.Operations, info.ProtocolMinor)
	}
	for _, d := range decls.Strategies {
		t.Run("strategy/"+d.ID, func(t *testing.T) {
			if err := checkStrategy(ext, d); err != nil {
				t.Error(err)
			}
			if info.ProtocolMinor >= protocol.PreviewMinor {
				if err := checkStrategyPreview(ext, d); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for _, d := range decls.Models {
		t.Run("model/"+d.ID, func(t *testing.T) {
			if err := checkVirtualModel(ext, d); err != nil {
				t.Error(err)
			}
			if info.ProtocolMinor >= protocol.PreviewMinor {
				if err := checkModelPreview(ext, d); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func routeBudget(declared *int) time.Duration {
	if declared == nil {
		return routers.DefaultBudgetMS * time.Millisecond
	}
	return time.Duration(*declared) * time.Millisecond
}

func routeRequest() protocol.HookRequest {
	return protocol.HookRequest{ID: hookRequestID, Entry: "generate", Format: "openai.chat", Model: hookModel, Client: "pluxy-conformance"}
}

func askRoute(c routers.Caller, budget time.Duration, call protocol.RouteCall) (protocol.RouteResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	res, err := c.Route(ctx, budget, call)
	if err != nil {
		return res, err
	}
	if res.Type != protocol.TypeRouteResult {
		return res, fmt.Errorf("the result frame has type %q, want %q", res.Type, protocol.TypeRouteResult)
	}
	if res.Error != "" {
		return res, fmt.Errorf("it answered with the error %q", res.Error)
	}
	return res, nil
}

type strategyProbe struct {
	name string
	req  protocol.RouteStrategyRequest
}

func strategyProbes() []strategyProbe {
	pct := func(v float64) *float64 { return &v }
	week := int64(7 * 24 * 3600)
	now := time.Now().Unix()
	candidates := []protocol.RouteCandidate{
		{ID: "conformance-a", Provider: "conformance/provider", Kind: "oauth", Model: hookModel, Priority: 1, Weight: 1, Active: 2, Plan: "pro", QuotaAt: now,
			Limits: []protocol.QuotaLimit{
				{ID: "five_hour", UsedPercent: pct(40), ResetsAt: now + 3600, WindowSeconds: 5 * 3600},
				{ID: "weekly", UsedPercent: pct(25), ResetsAt: now + week/2, WindowSeconds: week},
			}},
		{ID: "conformance-b", Provider: "conformance/provider", Kind: "api_key", Model: hookModel, Priority: 1, Weight: 3, Active: 0},
		{ID: "conformance-c", Provider: "conformance/other", Kind: "oauth", Model: hookModel, Priority: 1, Weight: 1, Active: 1, QuotaAt: now,
			Limits: []protocol.QuotaLimit{
				{ID: "feature", Feature: true, UsedPercent: pct(90)},
				{ID: "unlimited", Unlimited: true},
				{ID: "sonnet", UsedPercent: pct(10), Models: []string{hookModel}},
			}},
	}
	return []strategyProbe{
		{"first, three accounts", protocol.RouteStrategyRequest{Model: hookModel, Reason: protocol.RouteFirst, Request: routeRequest(), Candidates: candidates}},
		{"retry, two accounts", protocol.RouteStrategyRequest{Model: hookModel, Reason: protocol.RouteRetry, Request: routeRequest(), Candidates: candidates[1:],
			Failed: &protocol.RouteFailure{Model: hookModel, Account: candidates[0].ID, Code: "rate_limit", Message: "slow down"}}},
	}
}

func checkStrategy(c routers.Caller, d routers.StrategyDecl) error {
	budget := routeBudget(d.BudgetMS)
	for _, p := range strategyProbes() {
		for i := 1; i <= 2; i++ {
			req := p.req
			start := time.Now()
			res, err := askRoute(c, budget, protocol.RouteCall{Router: d.ID, Kind: protocol.RouterStrategy, Strategy: &req})
			if err != nil {
				if i == 2 {
					return fmt.Errorf("strategy %s, %s: a second call on the same connection failed: %w", d.ID, p.name, err)
				}
				return fmt.Errorf("strategy %s, %s: %w", d.ID, p.name, err)
			}
			if err := checkOrder(req.Candidates, res, time.Since(start), budget); err != nil {
				return fmt.Errorf("strategy %s, %s: %w", d.ID, p.name, err)
			}
		}
	}
	return nil
}

func checkOrder(candidates []protocol.RouteCandidate, res protocol.RouteResult, took, budget time.Duration) error {
	if len(res.Targets) > 0 || len(res.State) > 0 {
		return fmt.Errorf("a strategy answers with an order, and it answered with targets %v or state %s", res.Targets, res.State)
	}
	if len(res.Order) == 0 {
		return fmt.Errorf("its order is empty; it must name at least one of the %d accounts it was given", len(candidates))
	}
	given := make([]string, 0, len(candidates))
	for _, cand := range candidates {
		given = append(given, cand.ID)
	}
	for i, id := range res.Order {
		if !slices.Contains(given, id) {
			return fmt.Errorf("its order names %q, which is not one of the accounts it was given (%s)", id, strings.Join(given, ", "))
		}
		if slices.Index(res.Order, id) != i {
			return fmt.Errorf("its order names %q twice", id)
		}
	}
	if res.ValidMS < 0 || res.ValidMS > protocol.MaxRouteValidMS {
		return fmt.Errorf("its valid_ms is %d; want 0 to %d", res.ValidMS, protocol.MaxRouteValidMS)
	}
	if took > budget {
		return fmt.Errorf("it answered in %v, over its budget of %v", took, budget)
	}
	return nil
}

type modelProbe struct {
	name     string
	reason   string
	previous string
	failed   *protocol.RouteFailure
}

func modelProbes() []modelProbe {
	return []modelProbe{
		{name: "a new conversation", reason: protocol.RouteUser},
		{name: "a continuation", reason: protocol.RouteContinuation, previous: hookModel},
		{name: "a retry", reason: protocol.RouteRetry, previous: hookModel,
			failed: &protocol.RouteFailure{Model: hookModel, Code: "overloaded", Message: "try again later"}},
	}
}

func checkVirtualModel(c routers.Caller, d routers.ModelDecl) error {
	budget := routeBudget(d.BudgetMS)
	var state json.RawMessage
	for _, p := range modelProbes() {
		for i := 1; i <= 2; i++ {
			req := protocol.RouteModelRequest{Model: d.ID, Reason: p.reason, Previous: p.previous, Failed: p.failed, State: state, Request: routeRequest()}
			if slices.Contains(d.Needs, routers.NeedsPrompt) {
				req.Prompt = routePrompt
			}
			start := time.Now()
			res, err := askRoute(c, budget, protocol.RouteCall{Router: d.ID, Kind: protocol.RouterModel, Model: &req})
			if err != nil {
				if i == 2 {
					return fmt.Errorf("virtual model %s, %s: a second call on the same connection failed: %w", d.ID, p.name, err)
				}
				return fmt.Errorf("virtual model %s, %s: %w", d.ID, p.name, err)
			}
			if err := checkTargets(res, time.Since(start), budget); err != nil {
				return fmt.Errorf("virtual model %s, %s: %w", d.ID, p.name, err)
			}
			state = res.State
		}
	}
	return nil
}

func checkTargets(res protocol.RouteResult, took, budget time.Duration) error {
	if len(res.Order) > 0 || res.ValidMS != 0 {
		return fmt.Errorf("a virtual model answers with targets, and it answered with an order %v or valid_ms %d", res.Order, res.ValidMS)
	}
	if n := len(res.Targets); n < 1 || n > protocol.MaxRouteTargets {
		return fmt.Errorf("it named %d models; want 1 to %d", n, protocol.MaxRouteTargets)
	}
	for _, m := range res.Targets {
		if m == "" || strings.TrimSpace(m) != m || strings.ContainsFunc(m, unicode.IsControl) {
			return fmt.Errorf("it named %q, which is not a model's name", m)
		}
	}
	if len(res.State) > protocol.MaxRouteState {
		return fmt.Errorf("its state is %d bytes; at most %d", len(res.State), protocol.MaxRouteState)
	}
	if len(res.State) > 0 && !json.Valid(res.State) {
		return fmt.Errorf("its state is not JSON: %s", res.State)
	}
	if took > budget {
		return fmt.Errorf("it answered in %v, over its budget of %v", took, budget)
	}
	return nil
}

func firstRouter(d routers.Decls) (func(routers.Caller) error, bool) {
	switch {
	case len(d.Strategies) > 0:
		return func(c routers.Caller) error { return checkStrategy(c, d.Strategies[0]) }, true
	case len(d.Models) > 0:
		return func(c routers.Caller) error { return checkVirtualModel(c, d.Models[0]) }, true
	}
	return nil, false
}

func checkStrategyPreview(c routers.Caller, d routers.StrategyDecl) error {
	budget := routeBudget(d.BudgetMS)
	req := strategyProbes()[0].req
	req.Request = protocol.HookRequest{}
	start := time.Now()
	res, err := askRoute(c, budget, protocol.RouteCall{Router: d.ID, Kind: protocol.RouterStrategy, Preview: true, Strategy: &req})
	if err == nil {
		err = checkOrder(req.Candidates, res, time.Since(start), budget)
	}
	if err != nil {
		return fmt.Errorf("strategy %s, a preview: %w", d.ID, err)
	}
	return nil
}

func checkModelPreview(c routers.Caller, d routers.ModelDecl) error {
	budget := routeBudget(d.BudgetMS)
	req := protocol.RouteModelRequest{Model: d.ID, Reason: protocol.RouteUser}
	start := time.Now()
	res, err := askRoute(c, budget, protocol.RouteCall{Router: d.ID, Kind: protocol.RouterModel, Preview: true, Model: &req})
	if err == nil {
		err = checkTargets(res, time.Since(start), budget)
	}
	if err != nil {
		return fmt.Errorf("virtual model %s, a preview: %w", d.ID, err)
	}
	return nil
}
