package route

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/catalogue"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type gatedModelStream struct {
	n       int
	reached func()
	gate    <-chan struct{}
	giveUp  <-chan struct{}
}

func (s *gatedModelStream) Next() llm.Event {
	s.n++
	if s.n == 2 {
		s.reached()
		select {
		case <-s.gate:
		case <-s.giveUp:
		}
	}
	if s.n <= 50 {
		return llm.Event{Type: llm.EventTextDelta}
	}
	return llm.Event{Type: llm.EventFinish}
}
func (s *gatedModelStream) Close() {}

func TestRefreshMidStream(t *testing.T) {
	const refreshesMidStream = 3
	var (
		armOnce, gateOnce sync.Once
		armed             = make(chan struct{})
		gate              = make(chan struct{})
		giveUp            = make(chan struct{})
	)
	giveUpTimer := time.AfterFunc(30*time.Second, func() { close(giveUp) })
	t.Cleanup(func() { giveUpTimer.Stop() })
	attempt := func(ctx context.Context, ext string, a protocol.Account, req llm.Request) Stream {
		return &gatedModelStream{reached: func() { armOnce.Do(func() { close(armed) }) }, gate: gate, giveUp: giveUp}
	}
	r, err := New(Config{}, []Account{{ID: "a", Extension: "x"}, {ID: "b", Extension: "x"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	var flip, reads atomic.Int64
	catalog := func(ctx context.Context, a Account, c *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		reads.Add(1)
		if flip.Add(1)%2 == 0 {
			return &protocol.ModelList{Models: []protocol.Model{{ID: "other"}}}, nil
		}
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m"}, {ID: "other"}}}, nil
	}
	r.UseCatalog(catalog)

	stop := make(chan struct{})
	var refreshes atomic.Int64
	var refreshWG sync.WaitGroup
	refreshWG.Go(func() {
		midStream := 0
		for {
			select {
			case <-stop:
				return
			default:
				r.RefreshModels(context.Background(), "")
				refreshes.Add(1)
				select {
				case <-armed:
					if midStream++; midStream == refreshesMidStream {
						gateOnce.Do(func() { close(gate) })
					}
				default:
				}
			}
		}
	})

	r.Models(context.Background())
	readsBefore := reads.Load()
	if readsBefore == 0 {
		t.Fatalf("reading the model list read no account")
	}

	var wg sync.WaitGroup
	var served, refused, torn atomic.Int64
	for range 400 {
		wg.Go(func() {
			s := r.Generate(context.Background(), Request{LLM: llm.Request{Model: "m"}})
			defer s.Close()
			ev := s.Next()
			if ev.Type == llm.EventError {
				if ev.Error.ProviderCode != "model_not_found" {
					t.Errorf("unexpected error: %+v", ev.Error)
				}
				refused.Add(1)
				return
			}
			n := 1
			for !ev.Terminal() {
				ev = s.Next()
				n++
			}
			if ev.Type != llm.EventFinish || n != 51 {
				torn.Add(1)
			}
			served.Add(1)
		})
	}
	wg.Wait()
	readsDuring := reads.Load() - readsBefore
	close(stop)
	refreshWG.Wait()
	t.Logf("served whole=%d refused before start=%d torn=%d refreshes=%d list reads during the streams=%d",
		served.Load(), refused.Load(), torn.Load(), refreshes.Load(), readsDuring)
	select {
	case <-gate:
	default:
		t.Fatalf("%d refreshes ran, none of them while a stream was open", refreshes.Load())
	}
	if torn.Load() != 0 {
		t.Fatalf("%d streams were cut or changed mid-reply", torn.Load())
	}
	if served.Load() == 0 {
		t.Fatalf("expected at least one served stream, got 0")
	}
	if readsDuring < 2 {
		t.Fatalf("%d account model list reads while the streams ran, want a refresh of both accounts: no refresh did anything", readsDuring)
	}
}

func TestModelListRefreshTimerAndJitter(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a"})
	var (
		mu     sync.Mutex
		calls  int
		models = []string{"m1"}
	)
	h.r.UseCatalog(func(_ context.Context, _ Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		out := make([]protocol.Model, len(models))
		for i, id := range models {
			out[i] = protocol.Model{ID: id}
		}
		return &protocol.ModelList{Models: out}, nil
	})
	h.runOK("m1")
	if calls != 1 {
		t.Fatalf("initial calls = %d, want 1", calls)
	}

	mu.Lock()
	models = []string{"m1", "m2"}
	mu.Unlock()

	h.now = h.now.Add(catalogRefresh - time.Minute)
	h.r.RefreshDue(context.Background())
	if calls != 1 {
		t.Fatalf("calls at 29m = %d, want 1", calls)
	}

	h.now = h.now.Add(time.Minute)
	h.r.RefreshDue(context.Background())
	if calls != 2 {
		t.Fatalf("calls at 30m = %d, want 2", calls)
	}
	if got := modelIDs(&protocol.ModelList{Models: h.r.Models(context.Background())}); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("models after 30m refresh = %v, want [m1 m2]", got)
	}

	h.r.rand = func() float64 { return 1.0 }
	h.r.RefreshModels(context.Background(), "a")
	mu.Lock()
	callsBefore := calls
	models = []string{"m1", "m2", "m3"}
	mu.Unlock()

	h.now = h.now.Add(catalogRefresh)
	h.r.RefreshDue(context.Background())
	if calls != callsBefore {
		t.Fatalf("refreshed at 30m despite full jitter: calls=%d, want %d", calls, callsBefore)
	}
	h.now = h.now.Add(catalogRefreshJitter)
	h.r.RefreshDue(context.Background())
	if calls != callsBefore+1 {
		t.Fatalf("did not refresh after 30m + jitter: calls=%d, want %d", calls, callsBefore+1)
	}
	if got := modelIDs(&protocol.ModelList{Models: h.r.Models(context.Background())}); !slices.Equal(got, []string{"m1", "m2", "m3"}) {
		t.Fatalf("models after jittered refresh = %v, want [m1 m2 m3]", got)
	}
}

func TestModelListRefreshKeepsLastGood(t *testing.T) {
	oldTimeout := catalogTimeout
	catalogTimeout = 40 * time.Millisecond
	defer func() { catalogTimeout = oldTimeout }()

	h := newHarness(t, Config{}, Account{ID: "a"})
	var (
		mu   sync.Mutex
		mode = "ok"
		gate chan struct{}
	)
	h.r.UseCatalog(func(ctx context.Context, _ Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		mu.Lock()
		m, g := mode, gate
		mu.Unlock()
		switch m {
		case "ok":
			return &protocol.ModelList{Models: []protocol.Model{{ID: "m1"}}}, nil
		case "fail":
			return nil, &llm.Error{Code: llm.CodeUpstream, Message: "boom"}
		case "empty":
			return &protocol.ModelList{Models: []protocol.Model{}}, nil
		case "hang":
			<-ctx.Done()
			return nil, &llm.Error{Code: llm.CodeCancelled, Message: "timed out"}
		case "gated":
			<-g
			return &protocol.ModelList{Models: []protocol.Model{{ID: "m1"}, {ID: "m2"}}}, nil
		}
		return nil, nil
	})
	h.runOK("m1")

	for _, tc := range []string{"fail", "hang", "empty"} {
		mu.Lock()
		mode = tc
		mu.Unlock()
		res := h.r.RefreshModels(context.Background(), "a")
		if len(res) != 1 || res[0].Models != 1 || !res[0].Kept || res[0].Error == "" {
			t.Fatalf("mode %s: RefreshModels = %+v, want Models=1 Kept=true Error!=empty", tc, res)
		}
		if got := modelIDs(&protocol.ModelList{Models: h.r.Models(context.Background())}); !slices.Equal(got, []string{"m1"}) {
			t.Fatalf("mode %s: Models = %v, want [m1]", tc, got)
		}
		h.runOK("m1")
		if evs := h.run(h.req("unknown")); evs[0].Error == nil || evs[0].Error.ProviderCode != "model_not_found" {
			t.Fatalf("mode %s: unknown model was not refused (list reverted to unknown): %+v", tc, evs[0])
		}
	}

	g := make(chan struct{})
	mu.Lock()
	mode, gate = "gated", g
	mu.Unlock()
	refreshDone := make(chan []RefreshResult, 1)
	go func() {
		refreshDone <- h.r.RefreshModels(context.Background(), "a")
	}()
	h.runOK("m1")
	close(g)
	res := <-refreshDone
	if len(res) != 1 || res[0].Models != 2 || res[0].Kept || res[0].Error != "" {
		t.Fatalf("gated refresh = %+v, want Models=2 Kept=false", res)
	}
}

func TestModelListRefreshKeepsLiveListOverFallback(t *testing.T) {
	live := func(ids ...string) *protocol.ModelList {
		out := make([]protocol.Model, len(ids))
		for i, id := range ids {
			out[i] = protocol.Model{ID: id}
		}
		return &protocol.ModelList{From: protocol.ModelListFromAccount, Models: out}
	}
	builtin := func(ids ...string) *protocol.ModelList {
		out := make([]protocol.Model, len(ids))
		for i, id := range ids {
			out[i] = protocol.Model{ID: id}
		}
		return &protocol.ModelList{From: protocol.ModelListFromExtension, Models: out}
	}
	served := func(h *harness) []string {
		t.Helper()
		return modelIDs(&protocol.ModelList{Models: h.r.Models(context.Background())})
	}

	start := func(first *protocol.ModelList) (*harness, func(*protocol.ModelList)) {
		h := newHarness(t, Config{}, Account{ID: "a"})
		var (
			mu   sync.Mutex
			list = first
		)
		h.r.UseCatalog(func(_ context.Context, _ Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
			mu.Lock()
			defer mu.Unlock()
			return list, nil
		})
		set := func(l *protocol.ModelList) {
			mu.Lock()
			list = l
			mu.Unlock()
		}
		h.runOK(first.Models[0].ID)
		return h, set
	}

	t.Run("account then fallback keeps the live list", func(t *testing.T) {
		h, set := start(live("m1"))
		set(builtin("f1"))
		res := h.r.RefreshModels(context.Background(), "a")
		if len(res) != 1 || res[0].Models != 1 || !res[0].Kept || res[0].Error == "" {
			t.Fatalf("RefreshModels = %+v, want Models=1 Kept=true Error!=empty", res)
		}
		if got := served(h); !slices.Equal(got, []string{"m1"}) {
			t.Fatalf("models after fallback refresh = %v, want [m1]", got)
		}
		h.runOK("m1")
		if evs := h.run(h.req("f1")); evs[0].Error == nil || evs[0].Error.ProviderCode != "model_not_found" {
			t.Fatalf("a model only the built-in list had was served: %+v", evs[0])
		}
	})

	t.Run("fallback then fallback replaces", func(t *testing.T) {
		h, set := start(builtin("f1"))
		h.runOK("f1")
		set(builtin("f2"))
		res := h.r.RefreshModels(context.Background(), "a")
		if len(res) != 1 || res[0].Models != 1 || res[0].Kept || res[0].Error != "" {
			t.Fatalf("RefreshModels = %+v, want Models=1 Kept=false", res)
		}
		if got := served(h); !slices.Equal(got, []string{"f2"}) {
			t.Fatalf("models after fallback refresh = %v, want [f2]", got)
		}
		h.runOK("f2")
	})

	t.Run("account then account replaces", func(t *testing.T) {
		h, set := start(live("m1"))
		set(live("m1", "m2"))
		res := h.r.RefreshModels(context.Background(), "a")
		if len(res) != 1 || res[0].Models != 2 || res[0].Kept || res[0].Error != "" {
			t.Fatalf("RefreshModels = %+v, want Models=2 Kept=false", res)
		}
		if got := served(h); !slices.Equal(got, []string{"m1", "m2"}) {
			t.Fatalf("models after live refresh = %v, want [m1 m2]", got)
		}
		h.runOK("m2")
	})
}

func TestSetAccountsRetainsUnchangedModelLists(t *testing.T) {
	h := newHarness(t, Config{},
		Account{ID: "a", Settings: json.RawMessage(`{"v":1}`)},
		Account{ID: "b", Settings: json.RawMessage(`{"v":1}`)},
	)
	var (
		mu    sync.Mutex
		reads = map[string]int{}
	)
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		mu.Lock()
		reads[a.ID]++
		mu.Unlock()
		return &protocol.ModelList{Models: []protocol.Model{{ID: a.ID + "-m"}}}, nil
	})
	h.runOK("a-m")
	h.runOK("b-m")

	err := h.r.SetAccounts([]Account{
		{ID: "a", Settings: json.RawMessage(`{"v":1}`)},
		{ID: "b", Settings: json.RawMessage(`{"v":2}`)},
	}, func(old, cur *Account) bool {
		return string(old.Settings) == string(cur.Settings)
	})
	if err != nil {
		t.Fatal(err)
	}
	h.runOK("a-m")
	h.runOK("b-m")

	mu.Lock()
	defer mu.Unlock()
	if reads["a"] != 1 || reads["b"] != 2 {
		t.Errorf("reads = %v, want a=1 (kept) and b=2 (re-read)", reads)
	}
}

func TestEmptyFirstReadIsKeptWithoutRetry(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a"})
	var (
		mu     sync.Mutex
		calls  int
		models = []protocol.Model{}
	)
	h.r.UseCatalog(func(_ context.Context, _ Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return &protocol.ModelList{Models: slices.Clone(models)}, nil
	})

	accounts, creds := h.r.snapshot()
	if got := h.r.served(context.Background(), accounts, creds, h.r.catalogFunc()); len(got) != 0 {
		t.Fatalf("served after empty first read = %v, want empty", got)
	}
	if calls != 1 {
		t.Fatalf("first read calls = %d, want 1", calls)
	}

	mu.Lock()
	models = []protocol.Model{{ID: "m1"}}
	mu.Unlock()
	h.now = h.now.Add(catalogRetry)
	if got := h.r.served(context.Background(), accounts, creds, h.r.catalogFunc()); len(got) != 0 {
		t.Fatalf("served at catalogRetry = %v, want empty", got)
	}
	if calls != 1 {
		t.Fatalf("calls after catalogRetry = %d, want 1 (empty first read must not retry every minute)", calls)
	}

	res := h.r.RefreshModels(context.Background(), "a")
	if len(res) != 1 || res[0].Models != 1 || res[0].Kept || res[0].Error != "" {
		t.Fatalf("RefreshModels after empty first read = %+v, want Models=1 Kept=false", res)
	}
	if got := modelIDs(&protocol.ModelList{Models: h.r.Models(context.Background())}); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("models after refresh = %v, want [m1]", got)
	}
}

func TestMergeModelKeepsTheNativeEntry(t *testing.T) {
	native := func(id string) *protocol.NativeModel {
		return &protocol.NativeModel{Format: protocol.NativeModelsAnthropic, Entry: json.RawMessage(`{"id":"` + id + `"}`)}
	}
	acct := &protocol.Model{ID: "claude-x", Native: native("from-account")}
	ext := &protocol.Model{ID: "claude-x", Native: native("from-extension")}
	cat := &protocol.Model{ID: "claude-x", ContextLength: 200000}
	if m, _, _ := MergeModel(acct, cat, ext); m.Native != acct.Native {
		t.Errorf("account, catalogue and extension: native %+v, want the account list's", m.Native)
	}
	if m, _, _ := MergeModel(nil, cat, ext); m.Native != ext.Native {
		t.Errorf("catalogue and extension: native %+v, want the extension list's", m.Native)
	}
	if m, _, _ := MergeModel(nil, cat, nil); m.Native != nil {
		t.Errorf("catalogue only: native %+v, want none", m.Native)
	}
}

func TestConfigNamedModelKeepsTheListedNativeEntry(t *testing.T) {
	native := &protocol.NativeModel{Format: protocol.NativeModelsAnthropic, Entry: json.RawMessage(`{"id":"claude-up","line":"opus"}`)}
	h := newHarness(t, Config{}, Account{ID: "named", Extension: "pluxy/claude",
		Models: []ModelEntry{{Name: "claude-up", Alias: "claude-pub"}, {Name: "claude-unlisted"}}})
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return &protocol.ModelList{From: protocol.ModelListFromAccount, NativeFormat: protocol.NativeModelsAnthropic,
			Models: []protocol.Model{{ID: "claude-up", Native: native}, {ID: "claude-other"}}}, nil
	})
	got := map[string]*protocol.NativeModel{}
	for _, m := range h.r.ServedModels(context.Background()) {
		got[m.ID] = m.Native
		if m.NativeFormat != protocol.NativeModelsAnthropic {
			t.Errorf("%s: native format %q, want the list's %q", m.ID, m.NativeFormat, protocol.NativeModelsAnthropic)
		}
	}
	if len(got) != 2 || got["claude-pub"] != native || got["claude-unlisted"] != nil {
		t.Errorf("served native entries = %v, want the listed entry under the alias and none for a model the list lacks", got)
	}
}

func TestServedModelSaysWhenItsListWasNotRead(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "down", Extension: "pluxy/openai-compatible", Models: []ModelEntry{{Name: "m-down"}}},
		Account{ID: "up", Extension: "pluxy/openai-compatible", Models: []ModelEntry{{Name: "m-up"}}})
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		if a.ID == "down" {
			return nil, &llm.Error{Code: llm.CodeUpstream, Message: "down"}
		}
		return &protocol.ModelList{}, nil
	})
	got := map[string]bool{}
	for _, m := range h.r.ServedModels(context.Background()) {
		got[m.ID] = m.ListUnread
	}
	if want := map[string]bool{"m-down": true, "m-up": false}; !maps.Equal(got, want) {
		t.Errorf("list unread = %v, want %v", got, want)
	}
}

func TestMergeModelLimitsAndCapabilities(t *testing.T) {
	catModels := map[string]protocol.Model{
		"gpt-5.6-luna": {
			ID:                  "gpt-5.6-luna",
			ContextLength:       922000,
			MaxCompletionTokens: 128000,
			Capabilities: &protocol.ModelCapabilities{
				Tools:            true,
				StructuredOutput: true,
				Vision:           true,
				Reasoning:        true,
				ReasoningLevels:  []string{"none", "low", "medium", "high", "xhigh", "max"},
			},
		},
		"kimi-k3": {
			ID:                  "kimi-k3",
			ContextLength:       1048576,
			MaxCompletionTokens: 65536,
			Capabilities: &protocol.ModelCapabilities{
				Tools:           true,
				Vision:          true,
				Reasoning:       true,
				ReasoningLevels: []string{"low", "high", "max"},
			},
		},
		"claude-sonnet-4-6": {
			ID:                  "claude-sonnet-4-6",
			ContextLength:       1000000,
			MaxCompletionTokens: 128000,
			Capabilities: &protocol.ModelCapabilities{
				Tools:            true,
				StructuredOutput: true,
				Vision:           true,
				PDF:              true,
				Reasoning:        true,
				ReasoningLevels:  []string{"low", "medium", "high", "max"},
			},
		},
	}

	h := newHarness(t, Config{},
		Account{ID: "codex-sub", Extension: "pluxy/codex"},
		Account{ID: "kimi-live", Extension: "pluxy/openai-compatible"},
		Account{ID: "claude-builtin", Extension: "pluxy/claude"},
		Account{ID: "custom-ext", Extension: "pluxy/custom"},
	)
	h.r.UseCatalogue(func(_ string, _ json.RawMessage, id string) (protocol.Model, bool) {
		m, ok := catModels[id]
		return m, ok
	})
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		switch a.ID {
		case "codex-sub":
			return &protocol.ModelList{
				OwnedBy: "openai",
				From:    protocol.ModelListFromAccount,
				Models: []protocol.Model{
					{ID: "gpt-5.6-luna", ContextLength: 272000},
				},
			}, nil
		case "kimi-live":
			return &protocol.ModelList{
				OwnedBy: "moonshot",
				From:    protocol.ModelListFromAccount,
				Models: []protocol.Model{
					{ID: "kimi-k3"},
				},
			}, nil
		case "claude-builtin":
			return &protocol.ModelList{
				OwnedBy: "anthropic",
				From:    protocol.ModelListFromExtension,
				Models: []protocol.Model{
					{ID: "claude-sonnet-4-6", ContextLength: 200000, MaxCompletionTokens: 64000},
				},
			}, nil
		case "custom-ext":
			return &protocol.ModelList{
				OwnedBy: "custom",
				From:    protocol.ModelListFromExtension,
				Models: []protocol.Model{
					{ID: "custom-only", ContextLength: 64000, MaxCompletionTokens: 8192},
				},
			}, nil
		}
		return nil, nil
	})

	served := h.r.ServedModels(context.Background())
	byID := map[string]ServedModel{}
	for _, m := range served {
		byID[m.ID] = m
	}

	luna, ok := byID["gpt-5.6-luna"]
	if !ok {
		t.Fatalf("gpt-5.6-luna missing from ServedModels")
	}
	if luna.ContextLength != 272000 || luna.MaxOutputTokens != 128000 || luna.MaxCompletionTokens != 128000 {
		t.Errorf("gpt-5.6-luna limits = (ctx=%d, out=%d, maxComp=%d), want (272000, 128000, 128000)",
			luna.ContextLength, luna.MaxOutputTokens, luna.MaxCompletionTokens)
	}
	if luna.From != protocol.ModelListFromAccount {
		t.Errorf("gpt-5.6-luna from = %q, want %q", luna.From, protocol.ModelListFromAccount)
	}
	if luna.Capabilities == nil || !luna.Capabilities.Tools || !luna.Capabilities.Vision ||
		!luna.Capabilities.Reasoning || !slices.Equal(luna.Capabilities.ReasoningLevels, []string{"none", "low", "medium", "high", "xhigh", "max"}) {
		t.Errorf("gpt-5.6-luna capabilities = %+v", luna.Capabilities)
	}

	kimi, ok := byID["kimi-k3"]
	if !ok {
		t.Fatalf("kimi-k3 missing from ServedModels")
	}
	if kimi.ContextLength != 1048576 || kimi.MaxOutputTokens != 65536 {
		t.Errorf("kimi-k3 limits = (%d, %d), want (1048576, 65536)", kimi.ContextLength, kimi.MaxOutputTokens)
	}
	if kimi.From != protocol.ModelListFromCatalogue {
		t.Errorf("kimi-k3 from = %q, want %q", kimi.From, protocol.ModelListFromCatalogue)
	}
	if kimi.Capabilities == nil || !kimi.Capabilities.Tools || !kimi.Capabilities.Reasoning {
		t.Errorf("kimi-k3 capabilities = %+v", kimi.Capabilities)
	}

	sonnet, ok := byID["claude-sonnet-4-6"]
	if !ok {
		t.Fatalf("claude-sonnet-4-6 missing from ServedModels")
	}
	if sonnet.ContextLength != 200000 || sonnet.MaxOutputTokens != 64000 {
		t.Errorf("claude-sonnet-4-6 limits = (%d, %d), want (200000, 64000)", sonnet.ContextLength, sonnet.MaxOutputTokens)
	}
	if sonnet.From != protocol.ModelListFromExtension {
		t.Errorf("claude-sonnet-4-6 from = %q, want %q", sonnet.From, protocol.ModelListFromExtension)
	}
	if sonnet.Capabilities == nil || !sonnet.Capabilities.PDF || !sonnet.Capabilities.Tools {
		t.Errorf("claude-sonnet-4-6 capabilities = %+v", sonnet.Capabilities)
	}

	custom, ok := byID["custom-only"]
	if !ok {
		t.Fatalf("custom-only missing from ServedModels")
	}
	if custom.ContextLength != 64000 || custom.MaxOutputTokens != 8192 || custom.From != protocol.ModelListFromExtension {
		t.Errorf("custom-only = (ctx=%d, out=%d, from=%q), want (64000, 8192, extension)",
			custom.ContextLength, custom.MaxOutputTokens, custom.From)
	}
	if custom.Capabilities != nil {
		t.Errorf("custom-only capabilities = %+v, want nil because models.dev does not carry it", custom.Capabilities)
	}
}

var embeddedCatalogue = sync.OnceValue(func() *catalogue.Catalogue { return catalogue.New(catalogue.Options{}) })

func declaredCatalogue(extension string, settings json.RawMessage, id string) (protocol.Model, bool) {
	var decl *protocol.Catalogue
	if extension == "pluxy/openai-compatible" {
		decl = &protocol.Catalogue{Any: true}
	}
	return embeddedCatalogue().LookupFor(decl, settings, id)
}

func TestDevinModelsDoNotBorrowOpenAICatalogueData(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "devin", Extension: "pluxy/devin"})
	h.r.UseCatalogue(declaredCatalogue)
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return &protocol.ModelList{
			OwnedBy: "openai",
			From:    protocol.ModelListFromExtension,
			Models: []protocol.Model{{
				ID:                  "devin/gpt-6-luna",
				ContextLength:       1000000,
				MaxCompletionTokens: 64000,
			}},
		}, nil
	})

	var got *ServedModel
	for _, m := range h.r.ServedModels(context.Background()) {
		if m.ID == "devin/gpt-6-luna" {
			m := m
			got = &m
			break
		}
	}
	if got == nil {
		t.Fatal("devin/gpt-6-luna missing from ServedModels")
	}
	if got.ContextLength != 1000000 || got.MaxOutputTokens != 64000 || got.Capabilities != nil || got.From != protocol.ModelListFromExtension {
		t.Errorf("devin/gpt-6-luna = %+v, want only its extension's 1000000/64000 limits and no capabilities", got)
	}
}

func TestAccountAliasDoesNotUsePublicCatalogueEntry(t *testing.T) {
	h := newHarness(t, Config{}, Account{
		ID:        "local",
		Extension: "pluxy/openai-compatible",
		Models:    []ModelEntry{{Name: "my-local-llama", Alias: "gpt-5.6-luna"}},
	})
	h.r.UseCatalogue(declaredCatalogue)

	var got *ServedModel
	for _, m := range h.r.ServedModels(context.Background()) {
		if m.ID == "gpt-5.6-luna" {
			m := m
			got = &m
			break
		}
	}
	if got == nil {
		t.Fatal("gpt-5.6-luna alias missing from ServedModels")
	}
	if got.ContextLength != 0 || got.MaxOutputTokens != 0 || got.MaxCompletionTokens != 0 || got.Capabilities != nil || got.From != "" {
		t.Errorf("gpt-5.6-luna alias = %+v, want no catalogue limits, capabilities or from", got)
	}
}

func TestMergeModelAlignsGeminiLimitsWithTheMergedLimits(t *testing.T) {
	acct := &protocol.Model{
		ContextLength:       1048576,
		MaxCompletionTokens: 65536,
		InputTokenLimit:     1048576,
		OutputTokenLimit:    65536,
	}
	cat := &protocol.Model{ContextLength: 500000, MaxCompletionTokens: 32768}
	got, maxOut, _ := MergeModel(acct, cat, nil)
	if got.ContextLength != 500000 || got.MaxCompletionTokens != 32768 ||
		got.InputTokenLimit != 500000 || got.OutputTokenLimit != 32768 || maxOut != 32768 {
		t.Errorf("merged limits = ctx=%d, out=%d, input=%d, output=%d, max_output_tokens=%d; want all context/input 500000 and all output/max 32768",
			got.ContextLength, got.MaxCompletionTokens, got.InputTokenLimit, got.OutputTokenLimit, maxOut)
	}
}

func hangingCatalog(t *testing.T, hang func(id string) bool) (CatalogFunc, *atomic.Int32) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var reads atomic.Int32
	return func(ctx context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		reads.Add(1)
		if hang(a.ID) {
			select {
			case <-release:
			case <-ctx.Done():
			case <-time.After(20 * time.Second):
			}
			return nil, &llm.Error{Code: llm.CodeCancelled, Message: "cancelled"}
		}
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m"}}}, nil
	}, &reads
}

func runWithin(t *testing.T, h *harness, req Request, limit time.Duration) []llm.Event {
	t.Helper()
	done := make(chan []llm.Event, 1)
	go func() { done <- h.run(req) }()
	select {
	case evs := <-done:
		return evs
	case <-time.After(limit):
		t.Fatalf("the request for %q was not answered within %s", req.LLM.Model, limit)
		return nil
	}
}

func TestAHangingModelListReadDoesNotHoldARequest(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a"}, Account{ID: "b"})
	var hang atomic.Bool
	catalog, _ := hangingCatalog(t, func(id string) bool { return id == "b" || hang.Load() })
	h.r.UseCatalog(catalog)
	if got := modelIDs(h.r.AccountList(context.Background(), "a")); !slices.Equal(got, []string{"m"}) {
		t.Fatalf("a's first list = %v, want [m]", got)
	}
	hang.Store(true)
	h.now = h.now.Add(catalogRefresh + catalogRefreshJitter)

	evs := runWithin(t, h, h.req("m"), time.Second)
	if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
		t.Fatalf("request failed: %+v", last.Error)
	}
	h.wantAttempts("a")
	h.r.lists.mu.Lock()
	refreshing, firstRead := h.r.lists.entries["a"].reading != nil, h.r.lists.entries["b"].firstRead() != nil
	h.r.lists.mu.Unlock()
	if !refreshing || !firstRead {
		t.Errorf("a refreshing %v, b's first read under way %v; want both reads still running behind the request", refreshing, firstRead)
	}
}

func TestAnAccountWithNoListYetServesNoOtherName(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "gateway", Extension: "pluxy/claude"},
		Account{ID: "own", Extension: "pluxy/claude", Models: []ModelEntry{{Name: "real"}}})
	release := make(chan *llm.Error)
	h.r.UseCatalog(func(ctx context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		if e := <-release; e != nil {
			return nil, e
		}
		return &protocol.ModelList{Models: []protocol.Model{{ID: "gw-model"}}}, nil
	})

	runWithin(t, h, h.req("real"), time.Second)
	h.wantAttempts("own")

	h.attempts = nil
	done := make(chan []llm.Event, 1)
	go func() { done <- h.run(h.req("made-up")) }()
	select {
	case evs := <-done:
		t.Fatalf("made-up answered before the gateway's list was read: %+v", evs[len(evs)-1])
	case <-time.After(100 * time.Millisecond):
	}
	release <- nil
	evs := <-done
	if e := evs[len(evs)-1].Error; e == nil || e.Code != llm.CodeNotFound || len(h.attempts) != 0 {
		t.Fatalf("made-up: last event %+v, attempts %v; want not_found and no attempt", evs[len(evs)-1], h.attempts)
	}
	runWithin(t, h, h.req("gw-model"), time.Second)
	h.wantAttempts("gateway")
}

func TestAFailedFirstReadLeavesTheAccountServingAnyName(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "gateway"})
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "HTTP 401"}
	})
	runWithin(t, h, h.req("any-name"), time.Second)
	h.wantAttempts("gateway")
}

func TestRefreshDueRetriesAFailedFirstRead(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a"})
	var fail atomic.Bool
	fail.Store(true)
	var reads atomic.Int32
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		reads.Add(1)
		if fail.Load() {
			return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "down"}
		}
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m"}}}, nil
	})
	h.r.RefreshDue(context.Background())
	if l := h.r.AccountList(context.Background(), "a"); l != nil || reads.Load() != 1 {
		t.Fatalf("after a failed first read: list %+v, %d reads; want none and 1", l, reads.Load())
	}
	fail.Store(false)
	h.r.RefreshDue(context.Background())
	if n := reads.Load(); n != 1 {
		t.Fatalf("%d reads before the retry is due, want 1", n)
	}
	h.now = h.now.Add(catalogRetry)
	h.r.RefreshDue(context.Background())
	if n := reads.Load(); n != 1 {
		t.Fatalf("%d reads after RefreshDue a minute after the failure, want 1: background retries wait for the refresh time", n)
	}
	h.now = h.now.Add(catalogRefresh)
	h.r.RefreshDue(context.Background())
	if n := reads.Load(); n != 2 {
		t.Fatalf("%d reads after RefreshDue with the retry due, want 2", n)
	}
	if got := modelIDs(h.r.AccountList(context.Background(), "a")); !slices.Equal(got, []string{"m"}) || reads.Load() != 2 {
		t.Errorf("after the retry: list %v, %d reads; want [m] and 2", got, reads.Load())
	}
}

func TestAnEmptyReadReplacesAKeptBuiltInList(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "gateway"})
	var empty atomic.Bool
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		if empty.Load() {
			return &protocol.ModelList{}, nil
		}
		return &protocol.ModelList{From: protocol.ModelListFromExtension, Models: []protocol.Model{{ID: "claude-x"}}}, nil
	})
	if got := modelIDs(h.r.AccountList(context.Background(), "gateway")); !slices.Equal(got, []string{"claude-x"}) {
		t.Fatalf("first list = %v, want the built-in [claude-x]", got)
	}
	empty.Store(true)
	if res := h.r.RefreshModels(context.Background(), "gateway"); len(res) != 1 || res[0].Kept || res[0].Models != 0 {
		t.Fatalf("refresh = %+v, want the empty list taken in place of the built-in one", res)
	}
	runWithin(t, h, h.req("gw-only"), time.Second)
	h.wantAttempts("gateway")
}

func TestVirtualModelWaitsForAnUnreadTarget(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a"}, Account{ID: "b"})
	release := make(chan struct{})
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		if a.ID == "b" {
			<-release
			return &protocol.ModelList{Models: []protocol.Model{{ID: "y"}}}, nil
		}
		return &protocol.ModelList{Models: []protocol.Model{{ID: "x"}}}, nil
	})
	h.r.AccountList(context.Background(), "a")
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return []string{"y"}, nil, nil
	}}}})
	done := make(chan []llm.Event, 1)
	go func() { done <- h.run(h.req("auto")) }()
	time.Sleep(20 * time.Millisecond)
	close(release)
	select {
	case evs := <-done:
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
			t.Fatalf("auto: %+v, want it sent to b once b's list named y", last.Error)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("auto was not answered")
	}
	h.wantAttempts("b")
}

func TestATurnedOffAccountWithNoListIsHeldNotUnread(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "off", Held: HealthDisabled})
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m"}}}, nil
	})
	evs := runWithin(t, h, h.req("m"), time.Second)
	if e := evs[len(evs)-1].Error; e == nil || !strings.Contains(e.Message, "turned off") {
		t.Fatalf("m: %+v, want the refusal to say the account is turned off", evs[len(evs)-1])
	}
}

func TestAHeldMatchStillWaitsForAnUnreadAccount(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "off", Held: HealthDisabled, Models: []ModelEntry{{Name: "m"}}}, Account{ID: "b"})
	release := make(chan struct{})
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		<-release
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m"}}}, nil
	})
	done := make(chan []llm.Event, 1)
	go func() { done <- h.run(h.req("m")) }()
	time.Sleep(20 * time.Millisecond)
	close(release)
	evs := <-done
	if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
		t.Fatalf("m: %+v, want it sent to b once b's list named m", last.Error)
	}
	h.wantAttempts("b")
}

func TestAChainWaitsForAnUnreadFirstStep(t *testing.T) {
	h := newHarness(t, Config{Chains: map[string][]Step{"c": {{Model: "y"}, {Model: "x"}}}},
		Account{ID: "a", Models: []ModelEntry{{Name: "x"}}}, Account{ID: "b"})
	release := make(chan struct{})
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		<-release
		return &protocol.ModelList{Models: []protocol.Model{{ID: "y"}}}, nil
	})
	done := make(chan []llm.Event, 1)
	go func() { done <- h.run(h.req("c")) }()
	time.Sleep(20 * time.Millisecond)
	close(release)
	<-done
	h.wantAttempts("b")
}

func TestAVirtualModelDoesNotWaitForARoutineRefresh(t *testing.T) {
	for _, running := range []bool{true, false} {
		h := newHarness(t, Config{}, Account{ID: "a"})
		var reads atomic.Int32
		release := make(chan struct{})
		h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
			if reads.Add(1) > 1 {
				<-release
			}
			return &protocol.ModelList{Models: []protocol.Model{{ID: "y"}}}, nil
		})
		h.r.UseHold((&runningSet{on: map[string]bool{"": running}}).hold)
		h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
			return []string{"y"}, nil, nil
		}}}})
		h.r.AccountList(context.Background(), "a")
		h.now = h.now.Add(catalogRefresh + catalogRefreshJitter)
		runWithin(t, h, h.req("auto"), time.Second)
		h.wantAttempts("a")
		want := map[bool]int32{true: 2, false: 1}[running]
		for deadline := time.Now().Add(200 * time.Millisecond); reads.Load() < want && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		}
		time.Sleep(20 * time.Millisecond)
		if n := reads.Load(); n != want {
			t.Errorf("provider running %v: %d list reads, want %d: a refresh behind the request only while the provider runs", running, n, want)
		}
		close(release)
	}
}

func TestARequestWaitingForAListOutlivesAnAccountsReload(t *testing.T) {
	failed := &llm.Error{Code: llm.CodeUpstream, Message: "boom"}
	for _, c := range []struct {
		name     string
		after    []Account
		same     bool
		reread   bool
		next     *protocol.ModelList
		err      *llm.Error
		attempts []string
	}{
		{"unchanged", []Account{{ID: "a"}, {ID: "b"}}, true, false, nil, nil, []string{"b"}},
		{"changed", []Account{{ID: "a"}, {ID: "b"}}, false, false, nil, nil, nil},
		{"removed", []Account{{ID: "a"}}, true, false, nil, nil, nil},
		{"changed and read again", []Account{{ID: "a"}, {ID: "b"}}, false, true, &protocol.ModelList{Models: []protocol.Model{{ID: "y"}}}, nil, nil},
		{"changed and read again with a failure", []Account{{ID: "a"}, {ID: "b"}}, false, true, nil, failed, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, Config{}, Account{ID: "a"}, Account{ID: "b"})
			started, release := make(chan struct{}, 4), make(chan struct{})
			var reads atomic.Int32
			h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
				if a.ID == "a" {
					return &protocol.ModelList{Models: []protocol.Model{{ID: "x"}}}, nil
				}
				if reads.Add(1) > 1 {
					return c.next, c.err
				}
				started <- struct{}{}
				<-release
				return &protocol.ModelList{Models: []protocol.Model{{ID: "y"}}}, nil
			})
			h.r.AccountList(context.Background(), "a")
			done := make(chan []llm.Event, 1)
			go func() { done <- h.run(h.req("y")) }()
			<-started
			if err := h.r.SetAccounts(c.after, func(old, cur *Account) bool { return c.same }); err != nil {
				t.Fatal(err)
			}
			if c.reread {
				h.r.AccountList(context.Background(), "b")
				if got := reads.Load(); got != 2 {
					t.Fatalf("the list of b was read %d times, want 2", got)
				}
			}
			close(release)
			evs := <-done
			h.wantAttempts(c.attempts...)
			if finished := evs[len(evs)-1].Type == llm.EventFinish; finished != (c.attempts != nil) {
				t.Errorf("last event %+v, want finished %v", evs[len(evs)-1], c.attempts != nil)
			}
		})
	}
}

func TestAnOutdatedCopyOfAnAccountKeepsOnlyItsOwnVersionsList(t *testing.T) {
	for _, c := range []struct {
		name   string
		same   bool
		unread bool
		ids    []string
	}{
		{"unchanged", true, false, []string{"y"}},
		{"changed", false, true, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, Config{}, Account{ID: "a"}, Account{ID: "b"})
			started, release := make(chan struct{}, 1), make(chan struct{})
			h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
				if a.ID == "b" {
					started <- struct{}{}
					<-release
				}
				return &protocol.ModelList{Models: []protocol.Model{{ID: "y"}}}, nil
			})
			read := make(chan struct{})
			go func() {
				h.r.AccountList(context.Background(), "b")
				close(read)
			}()
			<-started
			accounts := []Account{{ID: "a"}, {ID: "b"}}
			if err := h.r.SetAccounts(accounts, func(old, cur *Account) bool { return true }); err != nil {
				t.Fatal(err)
			}
			known, creds := h.r.knownSnapshot()
			b := known[slices.IndexFunc(known, func(a *Account) bool { return a.ID == "b" })]
			if err := h.r.SetAccounts(accounts, func(old, cur *Account) bool { return c.same }); err != nil {
				t.Fatal(err)
			}
			close(release)
			<-read
			got := h.r.peekLists([]*Account{b}, creds, h.r.catalogFunc(), useView)[0]
			if got.unread != c.unread || !slices.Equal(got.ids(), c.ids) {
				t.Errorf("outdated b: unread %v, ids %v; want unread %v, ids %v", got.unread, got.ids(), c.unread, c.ids)
			}
		})
	}
}
