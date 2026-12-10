package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/hooks"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/routers"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const fakeRouting = `{"strategies":[{"id":"order","title":"Order","summary":"Reverses the accounts.","budget_ms":300}],
	"models":[{"id":"pick","title":"Pick","summary":"Names a model.","needs":["prompt"],"budget_ms":300},
		{"id":"plain","title":"Plain","summary":"Names a model without the prompt.","budget_ms":300}]}`

func serveFakeRoutes() {
	flaw := os.Getenv("PLUXY_CONFORMANCE_ROUTE_FLAW")
	router, kind, _ := strings.Cut(flaw, ":")
	order := func(_ context.Context, call *sdk.StrategyCall) (*sdk.StrategyResult, error) {
		if call.Preview != (call.Request.ID == "") {
			return nil, fmt.Errorf("preview is %v with the request %q: core sends a request on every call but a preview", call.Preview, call.Request.ID)
		}
		ids := make([]string, 0, len(call.Candidates))
		for _, c := range call.Candidates {
			ids = append(ids, c.ID)
		}
		slices.Reverse(ids)
		if router == "order" {
			switch kind {
			case "unknown-id":
				ids = append(ids, "stranger")
			case "duplicate":
				ids = append(ids, ids[0])
			case "empty":
				ids = nil
			case "fails":
				return nil, errors.New("it broke")
			case "slow":
				time.Sleep(time.Second)
			}
		}
		return &sdk.StrategyResult{Order: ids, Valid: time.Second}, nil
	}
	model := func(wantsPrompt bool) sdk.VirtualModelHandler {
		id := map[bool]string{true: "pick", false: "plain"}[wantsPrompt]
		return func(_ context.Context, call *sdk.VirtualModelCall) (*sdk.VirtualModelResult, error) {
			if call.Preview != (call.Request.ID == "") {
				return nil, fmt.Errorf("preview is %v with the request %q: core sends a request on every call but a preview", call.Preview, call.Request.ID)
			}
			if (call.Prompt != "") != (wantsPrompt && !call.Preview) {
				return nil, fmt.Errorf("the prompt is %q, and the model wants it: %v", call.Prompt, wantsPrompt)
			}
			if call.Reason == protocol.RouteContinuation && len(call.State) == 0 {
				return nil, errors.New("a continuation without the state of the call before")
			}
			if call.Reason == protocol.RouteRetry && call.Failed == nil {
				return nil, errors.New("a retry without the failure")
			}
			res := &sdk.VirtualModelResult{Targets: []string{"big", "small"}, State: json.RawMessage(`{"seen":true}`)}
			if router == id {
				switch kind {
				case "none":
					res.Targets = nil
				case "nine":
					res.Targets = []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}
				case "blank":
					res.Targets = []string{"big", " "}
				case "fails":
					return nil, errors.New("it broke")
				}
			}
			return res, nil
		}
	}
	err := sdk.Serve(sdk.Extension{ID: "test/routes", Version: "0.1.0",
		Strategies:    map[string]sdk.StrategyHandler{"order": order},
		VirtualModels: map[string]sdk.VirtualModelHandler{"pick": model(true), "plain": model(false)},
	})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func fakeRoutesManifest(t *testing.T, flaw string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexport PLUXY_CONFORMANCE_TEST_MODE=routes PLUXY_CONFORMANCE_ROUTE_FLAW=%q\nexec %q\n", flaw, self)
	if err := os.WriteFile(filepath.Join(dir, "ext.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":2,"id":"test/routes","version":"0.1.0","title":"Fake routers","summary":"Routers for the conformance kit's tests.",
		"protocol":[0],"programs":{%q:"ext.sh"},"contributes":{"routing":%s}}`, runtime.GOOS+"/"+runtime.GOARCH, fakeRouting)
	mpath := filepath.Join(dir, host.ManifestFile)
	if err := os.WriteFile(mpath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return mpath
}

func startFakeRoutes(t *testing.T, flaw string) (*kit, *host.Extension) {
	t.Helper()
	manifest := fakeRoutesManifest(t, flaw)
	m, err := host.LoadManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{manifest: m, target: Target{Manifest: manifest}}
	return k, k.start(t)
}

func checkRouter(k *kit, ext *host.Extension, id string) error {
	decls := k.manifest.Contributions().Routing
	for _, d := range decls.Strategies {
		if d.ID == id {
			return checkStrategy(ext, d)
		}
	}
	for _, d := range decls.Models {
		if d.ID == id {
			return checkVirtualModel(ext, d)
		}
	}
	return fmt.Errorf("no router %s", id)
}

func TestRoutesCheckPassesARouterProgramThatFollowsTheProtocol(t *testing.T) {
	k, ext := startFakeRoutes(t, "")
	for _, id := range []string{"order", "pick", "plain"} {
		if err := checkRouter(k, ext, id); err != nil {
			t.Errorf("router %s: %v", id, err)
		}
	}
	t.Run("routes", k.routes)
}

func TestRoutesCheckFailsWhatBreaksTheProtocol(t *testing.T) {
	for _, tc := range []struct{ flaw, want string }{
		{"order:unknown-id", `"stranger", which is not one of the accounts`},
		{"order:duplicate", "twice"},
		{"order:empty", "order is empty"},
		{"order:fails", `the error "it broke"`},
		{"order:slow", "did not answer within"},
		{"pick:none", "named 0 models"},
		{"pick:nine", "named 9 models"},
		{"pick:blank", `it named " ", which is not a model's name`},
		{"pick:fails", `the error "it broke"`},
		{"plain:none", "named 0 models"},
	} {
		t.Run(tc.flaw, func(t *testing.T) {
			router, _, _ := strings.Cut(tc.flaw, ":")
			k, ext := startFakeRoutes(t, tc.flaw)
			err := checkRouter(k, ext, router)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the check = %v, want an error saying %q", err, tc.want)
			}
		})
	}
}

type fakeRouteCaller struct {
	calls  []protocol.RouteCall
	answer func(n int, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error)
}

func (f *fakeRouteCaller) Route(_ context.Context, _ time.Duration, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
	f.calls = append(f.calls, call)
	return f.answer(len(f.calls), call)
}

func TestRouteProbesSendEachRouterWhatItDeclares(t *testing.T) {
	t.Run("a strategy gets two or more accounts with readings, and a failure on a retry", func(t *testing.T) {
		c := &fakeRouteCaller{answer: func(_ int, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
			ids := make([]string, 0)
			for _, cand := range call.Strategy.Candidates {
				ids = append(ids, cand.ID)
			}
			return protocol.RouteResult{Type: protocol.TypeRouteResult, Order: ids}, nil
		}}
		if err := checkStrategy(c, routers.StrategyDecl{ID: "s"}); err != nil {
			t.Fatal(err)
		}
		if len(c.calls) != 4 {
			t.Fatalf("%d calls, want two for each of two probes", len(c.calls))
		}
		first, retry := c.calls[0], c.calls[2]
		if first.Kind != protocol.RouterStrategy || first.Router != "s" || first.Model != nil || first.Strategy.Reason != protocol.RouteFirst || first.Strategy.Failed != nil ||
			len(first.Strategy.Candidates) < 2 || first.Strategy.Request.ID == "" || first.Strategy.Model == "" {
			t.Errorf("first call %+v, request %+v", first, first.Strategy)
		}
		if retry.Strategy.Reason != protocol.RouteRetry || retry.Strategy.Failed == nil || len(retry.Strategy.Candidates) < 2 {
			t.Errorf("retry call %+v", retry.Strategy)
		}
		withReading := 0
		for _, cand := range first.Strategy.Candidates {
			if cand.ID == "" || cand.Provider == "" || cand.Model == "" {
				t.Errorf("candidate %+v lacks an id, provider or model", cand)
			}
			if len(cand.Limits) > 0 {
				withReading++
			}
		}
		if withReading == 0 || withReading == len(first.Strategy.Candidates) {
			t.Errorf("%d of %d candidates have a reading; want some with and some without", withReading, len(first.Strategy.Candidates))
		}
	})
	t.Run("a virtual model gets the prompt only when it declares needing it, and the state it returned", func(t *testing.T) {
		for _, needs := range [][]string{nil, {routers.NeedsPrompt}} {
			c := &fakeRouteCaller{answer: func(n int, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
				return protocol.RouteResult{Type: protocol.TypeRouteResult, Targets: []string{"m"}, State: json.RawMessage(fmt.Sprintf(`{"n":%d}`, n))}, nil
			}}
			if err := checkVirtualModel(c, routers.ModelDecl{ID: "auto", Needs: needs}); err != nil {
				t.Fatal(err)
			}
			if len(c.calls) != 6 {
				t.Fatalf("%d calls, want two for each of three probes", len(c.calls))
			}
			for i, call := range c.calls {
				req := call.Model
				if call.Kind != protocol.RouterModel || call.Router != "auto" || call.Strategy != nil || req.Model != "auto" || req.Request.ID == "" {
					t.Errorf("call %d: %+v, request %+v", i, call, req)
				}
				if (req.Prompt != "") != (needs != nil) {
					t.Errorf("call %d with needs %v got the prompt %q", i, needs, req.Prompt)
				}
				if want := fmt.Sprintf(`{"n":%d}`, i); i > 0 && string(req.State) != want {
					t.Errorf("call %d got the state %s, want the one the call before returned, %s", i, req.State, want)
				}
			}
			if r := c.calls[0].Model.Reason; r != protocol.RouteUser {
				t.Errorf("the first call's reason is %q", r)
			}
			if c.calls[2].Model.Reason != protocol.RouteContinuation || c.calls[2].Model.Previous == "" {
				t.Errorf("the third call: %+v", c.calls[2].Model)
			}
			if r := c.calls[4].Model; r.Reason != protocol.RouteRetry || r.Failed == nil || r.Previous == "" {
				t.Errorf("the fifth call: %+v", r)
			}
		}
	})
}

func TestCheckOrderAndTargetsFailWhatTheSDKCannotSend(t *testing.T) {
	cands := []protocol.RouteCandidate{{ID: "a"}, {ID: "b"}}
	budget := time.Second
	for _, tc := range []struct {
		name string
		res  protocol.RouteResult
		want string
	}{
		{"valid_ms over the limit", protocol.RouteResult{Order: []string{"a"}, ValidMS: protocol.MaxRouteValidMS + 1}, "valid_ms"},
		{"a negative valid_ms", protocol.RouteResult{Order: []string{"a"}, ValidMS: -1}, "valid_ms"},
		{"targets from a strategy", protocol.RouteResult{Order: []string{"a"}, Targets: []string{"m"}}, "answers with an order"},
		{"state from a strategy", protocol.RouteResult{Order: []string{"a"}, State: json.RawMessage("1")}, "answers with an order"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkOrder(cands, tc.res, time.Millisecond, budget); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("checkOrder = %v, want %q", err, tc.want)
			}
		})
	}
	if err := checkOrder(cands, protocol.RouteResult{Order: []string{"b"}}, 2*budget, budget); err == nil || !strings.Contains(err.Error(), "over its budget") {
		t.Errorf("a slow order: %v", err)
	}
	if err := checkOrder(cands, protocol.RouteResult{Order: []string{"b", "a"}, ValidMS: protocol.MaxRouteValidMS}, 0, budget); err != nil {
		t.Errorf("a good order: %v", err)
	}
	huge := json.RawMessage(`"` + strings.Repeat("x", protocol.MaxRouteState) + `"`)
	for _, tc := range []struct {
		name string
		res  protocol.RouteResult
		want string
	}{
		{"an order from a virtual model", protocol.RouteResult{Targets: []string{"m"}, Order: []string{"a"}}, "answers with targets"},
		{"valid_ms from a virtual model", protocol.RouteResult{Targets: []string{"m"}, ValidMS: 10}, "answers with targets"},
		{"an empty name", protocol.RouteResult{Targets: []string{""}}, "not a model's name"},
		{"a name with a control character", protocol.RouteResult{Targets: []string{"a\nb"}}, "not a model's name"},
		{"state over the limit", protocol.RouteResult{Targets: []string{"m"}, State: huge}, "bytes; at most"},
		{"state that is not JSON", protocol.RouteResult{Targets: []string{"m"}, State: json.RawMessage("{oops")}, "not JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkTargets(tc.res, time.Millisecond, budget); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("checkTargets = %v, want %q", err, tc.want)
			}
		})
	}
	atLimit := json.RawMessage(`"` + strings.Repeat("x", protocol.MaxRouteState-2) + `"`)
	if err := checkTargets(protocol.RouteResult{Targets: []string{"1", "2", "3", "4", "5", "6", "7", "8"}, State: atLimit}, 0, budget); err != nil {
		t.Errorf("eight targets and state at the limit: %v", err)
	}
}

func TestPreviewProbesSendNoRequestAndCatchARouterThatFailsThem(t *testing.T) {
	answer := func(_ int, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
		if call.Strategy != nil {
			return protocol.RouteResult{Type: protocol.TypeRouteResult, Order: []string{call.Strategy.Candidates[0].ID}}, nil
		}
		return protocol.RouteResult{Type: protocol.TypeRouteResult, Targets: []string{"m"}}, nil
	}
	c := &fakeRouteCaller{answer: answer}
	if err := checkStrategyPreview(c, routers.StrategyDecl{ID: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := checkModelPreview(c, routers.ModelDecl{ID: "auto", Needs: []string{routers.NeedsPrompt}}); err != nil {
		t.Fatal(err)
	}
	for i, call := range c.calls {
		if !call.Preview {
			t.Errorf("call %d is not a preview", i)
		}
		if s := call.Strategy; s != nil && (s.Request.ID != "" || len(s.Candidates) < 2) {
			t.Errorf("strategy preview %+v", s)
		}
		if m := call.Model; m != nil && (m.Request.ID != "" || m.Prompt != "") {
			t.Errorf("virtual model preview %+v", m)
		}
	}
	failing := &fakeRouteCaller{answer: func(int, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
		return protocol.RouteResult{Type: protocol.TypeRouteResult, Error: "no previews here"}, nil
	}}
	if err := checkStrategyPreview(failing, routers.StrategyDecl{ID: "s"}); err == nil || !strings.Contains(err.Error(), "strategy s, a preview") {
		t.Errorf("a strategy that fails previews: %v", err)
	}
	if err := checkModelPreview(failing, routers.ModelDecl{ID: "auto"}); err == nil || !strings.Contains(err.Error(), "virtual model auto, a preview") {
		t.Errorf("a virtual model that fails previews: %v", err)
	}
}
