package sdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

// StrategyCall is one call to a routing strategy (protocol minor version 43), as core sends it.
type StrategyCall struct {
	ID string
	// Strategy is the strategy's id in the manifest; it is the key of Extension.Strategies that got
	// the call.
	Strategy string
	// Model is the model the accounts are asked for.
	Model string
	// Reason is protocol.RouteFirst for the first account of a request and protocol.RouteRetry for
	// the next one after an attempt failed.
	Reason string
	// Failed is the attempt that failed, on a retry.
	Failed *protocol.RouteFailure
	// Request is what core knows of the client's request.
	Request protocol.HookRequest
	// Candidates are the accounts core would choose between now; always at least two. They carry
	// no credential.
	Candidates []protocol.RouteCandidate
	// Preview is set when core asks what the strategy would answer now for a dry run (pluxy
	// route), not for a request: the handler must answer as it would for a request and change no
	// state it keeps. Request is empty then.
	Preview bool
	// BudgetMS is how long core waits for the result, from when it sent the call. ctx ends then.
	BudgetMS int64
}

// StrategyResult answers a StrategyCall.
type StrategyResult struct {
	// Order is account IDs from Candidates, best first.
	Order []string
	// Valid lets core reuse Order for the same model while the candidates stay the same; zero
	// means do not reuse it. At most protocol.MaxRouteValidMS milliseconds: a longer duration is
	// cut to that.
	Valid time.Duration
}

// StrategyHandler runs one routing strategy. ctx ends when the call's budget (call.BudgetMS) has
// passed since core sent it, when core closes the connection, or when the SDK shuts down. A
// strategy decides an order and never holds a credential. An error, a panic or a nil result is
// answered to core as the strategy failing, with the error's text, and the connection stays open:
// core then routes without the strategy's answer.
//
// Each connection runs its calls one at a time, in order, and shares its connections with the
// package's hooks and virtual models; connections run concurrently, so a handler may run for many
// calls at once.
type StrategyHandler func(ctx context.Context, call *StrategyCall) (*StrategyResult, error)

// VirtualModelCall is one call to a virtual model's router (protocol minor version 43), as core
// sends it.
type VirtualModelCall struct {
	ID string
	// Model is the virtual model's name, as the client asked for it; it is the key of
	// Extension.VirtualModels that got the call.
	Model string
	// Reason is protocol.RouteUser for a request that starts a conversation or has no session key,
	// protocol.RouteContinuation for one whose session's last request finished, and
	// protocol.RouteRetry for one whose session's last request failed.
	Reason string
	// Previous is the real model that served the session's last request.
	Previous string
	// Failed is how the session's last request failed, when Reason is protocol.RouteRetry.
	Failed *protocol.RouteFailure
	// State is what the router returned for this session last time; empty before it returned any.
	State json.RawMessage
	// Request is what core knows of the client's request.
	Request protocol.HookRequest
	// Prompt is the text of the request's last user message, at most protocol.MaxRoutePrompt
	// bytes. Core sends it only when the virtual model declares needs: ["prompt"] in its manifest.
	Prompt string
	// Preview is set when core asks what the virtual model would answer now for a dry run (pluxy
	// route), not for a request: the handler must answer as it would for a request and change no
	// state it keeps. Core keeps no State from a preview's result. Request and Prompt are empty
	// then.
	Preview bool
	// BudgetMS is how long core waits for the result, from when it sent the call. ctx ends then.
	BudgetMS int64
}

// VirtualModelResult answers a VirtualModelCall.
type VirtualModelResult struct {
	// Targets are real model names in the order core tries them: at most protocol.MaxRouteTargets.
	Targets []string
	// State is a JSON value of at most protocol.MaxRouteState bytes that core keeps for the
	// session and gives back in the next call's State. A longer or invalid value is an error.
	State json.RawMessage
}

// VirtualModelHandler runs one virtual model's router. ctx ends and errors are as for a
// StrategyHandler.
type VirtualModelHandler func(ctx context.Context, call *VirtualModelCall) (*VirtualModelResult, error)

func (ext Extension) routes() bool {
	return len(ext.Strategies) > 0 || len(ext.VirtualModels) > 0
}

func (s *server) runRoute(ctx context.Context, w *bufio.Writer, work hookWork) error {
	c := work.route
	hctx, stop := ctx, context.CancelFunc(func() {})
	if c.BudgetMS > 0 {
		hctx, stop = context.WithDeadline(ctx, work.at.Add(time.Duration(c.BudgetMS)*time.Millisecond))
	}
	defer stop()
	out := protocol.RouteResult{Type: protocol.TypeRouteResult, ID: c.ID}
	if err := s.decide(hctx, c, &out); err != nil {
		out = protocol.RouteResult{Type: protocol.TypeRouteResult, ID: c.ID, Error: err.Error()}
	}
	if err := protocol.WriteFrame(w, out); err != nil {
		return err
	}
	return w.Flush()
}

func (s *server) decide(ctx context.Context, c *protocol.RouteCall, out *protocol.RouteResult) error {
	switch {
	case c.Kind == protocol.RouterStrategy && c.Strategy != nil:
		h := s.ext.Strategies[c.Router]
		if h == nil {
			return fmt.Errorf("no handler for strategy %q", c.Router)
		}
		r := c.Strategy
		res, err := runStrategy(ctx, h, &StrategyCall{ID: c.ID, Strategy: c.Router, Model: r.Model, Reason: r.Reason, Failed: r.Failed,
			Request: r.Request, Candidates: r.Candidates, Preview: c.Preview, BudgetMS: c.BudgetMS})
		if err != nil {
			return err
		}
		if res == nil {
			return errors.New("the handler returned no result")
		}
		valid := min(res.Valid.Milliseconds(), protocol.MaxRouteValidMS)
		out.Order, out.ValidMS = res.Order, max(valid, 0)
	case c.Kind == protocol.RouterModel && c.Model != nil:
		h := s.ext.VirtualModels[c.Router]
		if h == nil {
			return fmt.Errorf("no handler for virtual model %q", c.Router)
		}
		r := c.Model
		res, err := runVirtualModel(ctx, h, &VirtualModelCall{ID: c.ID, Model: r.Model, Reason: r.Reason, Previous: r.Previous,
			Failed: r.Failed, State: r.State, Request: r.Request, Prompt: r.Prompt, Preview: c.Preview, BudgetMS: c.BudgetMS})
		if err != nil {
			return err
		}
		if res == nil {
			return errors.New("the handler returned no result")
		}
		if len(res.State) > protocol.MaxRouteState {
			return fmt.Errorf("the handler's state is %d bytes, over the %d-byte limit", len(res.State), protocol.MaxRouteState)
		}
		if len(res.State) > 0 && !json.Valid(res.State) {
			return errors.New("the handler's state is not JSON")
		}
		out.Targets, out.State = res.Targets, res.State
	default:
		return fmt.Errorf("a %q call for router %q has no matching request", c.Kind, c.Router)
	}
	return nil
}

func runStrategy(ctx context.Context, h StrategyHandler, call *StrategyCall) (res *StrategyResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = nil, fmt.Errorf("the handler panicked: %v", r)
		}
	}()
	return h(ctx, call)
}

func runVirtualModel(ctx context.Context, h VirtualModelHandler, call *VirtualModelCall) (res *VirtualModelResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = nil, fmt.Errorf("the handler panicked: %v", r)
		}
	}()
	return h(ctx, call)
}
