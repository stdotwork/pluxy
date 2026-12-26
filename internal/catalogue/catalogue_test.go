package catalogue

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var (
	anthropicDecl = &protocol.Catalogue{Providers: []string{"anthropic"}}
	openaiDecl    = &protocol.Catalogue{Providers: []string{"openai"}}
	moonshotDecl  = &protocol.Catalogue{Providers: []string{"moonshotai"}}
	xaiDecl       = &protocol.Catalogue{Providers: []string{"xai"}}
	metaDecl      = &protocol.Catalogue{Providers: []string{"meta"}}
	geminiDecl    = &protocol.Catalogue{Providers: []string{"google"}, When: []protocol.CatalogueWhen{{Setting: "vertex", Providers: []string{"google-vertex"}}}}
	anyDecl       = &protocol.Catalogue{Any: true}
)

func TestEmbeddedSnapshotCoversBuiltinLists(t *testing.T) {
	t.Parallel()
	cat := New(Options{})

	files := []struct {
		path     string
		decl     *protocol.Catalogue
		settings string
	}{
		{"../../extensions/claude/models.json", anthropicDecl, ""},
		{"../../extensions/codex/models.json", openaiDecl, ""},
		{"../../extensions/gemini/models.json", geminiDecl, ""},
		{"../../extensions/gemini/vertex-models.json", geminiDecl, `{"vertex":{}}`},
		{"../../extensions/kimi/models.json", moonshotDecl, ""},
		{"../../extensions/xai/models.json", xaiDecl, ""},
		{"../../extensions/meta/models.json", metaDecl, ""},
	}

	wantMissing := map[string]bool{
		"claude-3-7-sonnet-20250219":       true,
		"claude-3-5-haiku-20241022":        true,
		"codex-auto-review":                true,
		"gemini-3-pro-preview":             true,
		"gemini-3-pro":                     true,
		"kimi-k2":                          true,
		"kimi-k2-thinking":                 true,
		"kimi-k2.5":                        true,
		"kimi-k2.8":                        true,
		"kimi-k2.8-code":                   true,
		"kimi-k3-256k":                     true,
		"grok-4.7-build-fast":              true,
		"grok-imagine-image-2.0":           true,
		"grok-tts":                         true,
		"grok-voice-transcribe-2.0":        true,
		"grok-composer-2.5-fast":           true,
		"muse-wonder-1.0-contributor":      true,
		"muse-wonder-full-1.0":             true,
		"muse-wonder-full-1.0-contributor": true,
	}
	seenMissing := map[string]bool{}

	for _, file := range files {
		raw, err := os.ReadFile(file.path)
		if err != nil {
			t.Fatalf("read %s: %v", file.path, err)
		}
		ids := extractBuiltinModelIDs(t, file.path, raw)
		if len(ids) == 0 {
			t.Fatalf("%s: extracted 0 model IDs", file.path)
		}
		for _, id := range ids {
			m, ok := cat.LookupFor(file.decl, json.RawMessage(file.settings), id)
			if !ok {
				if wantMissing[id] {
					seenMissing[id] = true
					continue
				}
				t.Errorf("%s: model %q missing from embedded snapshot", file.path, id)
				continue
			}
			if wantMissing[id] {
				t.Errorf("%s: model %q is now present in embedded snapshot; remove it from wantMissing", file.path, id)
			}
			if m.ContextLength <= 0 {
				t.Errorf("%s: model %q has context_length %d, want > 0", file.path, id, m.ContextLength)
			}
			if m.Capabilities == nil {
				t.Errorf("%s: model %q has nil capabilities", file.path, id)
			}
		}
	}
	for id := range wantMissing {
		if !seenMissing[id] {
			t.Errorf("wantMissing lists %q, which was not missing from any built-in list", id)
		}
	}
}

func extractBuiltinModelIDs(t *testing.T, path string, raw []byte) []string {
	t.Helper()
	type item struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	pick := func(it item) string {
		if it.ID != "" {
			return it.ID
		}
		if it.Name != "" {
			return it.Name
		}
		return it.Slug
	}
	var wrapper struct {
		Models []item `json:"models"`
	}
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil && len(wrapper.Models) > 0 {
		for _, it := range wrapper.Models {
			add(pick(it))
		}
		return ids
	}
	var byPlan map[string][]item
	if err := json.Unmarshal(raw, &byPlan); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	for _, list := range byPlan {
		for _, it := range list {
			add(pick(it))
		}
	}
	return ids
}

func TestCatalogueRefresh(t *testing.T) {
	t.Parallel()

	var (
		mode       atomic.Int32
		ifNoneSeen atomic.Value
		hangWait   = make(chan struct{})
	)
	defer close(hangWait)

	const bodyV1 = `{
		"openai": {
			"models": {
				"gpt-refresh-test": {
					"limit": {"context": 400000, "input": 300000, "output": 64000},
					"modalities": {"input": ["text", "image"], "output": ["text"]},
					"tool_call": true,
					"reasoning": true,
					"reasoning_options": [{"type": "effort", "values": ["low", "medium", "high"]}],
					"structured_output": true
				},
				"gpt-status-only-deprecated": {
					"limit": {"context": 1000, "output": 100},
					"status": "deprecated",
					"last_updated": "2026-01-02",
					"release_date": "2025-01-02"
				}
			}
		}
	}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v := r.Header.Get("If-None-Match"); v != "" {
			ifNoneSeen.Store(v)
		}
		switch mode.Load() {
		case 0:
			w.Header().Set("ETag", `"etag-v1"`)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, bodyV1)
		case 1:
			w.WriteHeader(http.StatusNotModified)
		case 2:
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, "upstream down")
		case 3:
			w.WriteHeader(http.StatusOK)
		case 4:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{}`)
		case 5:
			select {
			case <-r.Context().Done():
			case <-hangWait:
			}
		case 6:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"reseller":{"models":{"gpt-refresh-test":{"limit":{"context":1}}}}}`)
		}
	}))
	t.Cleanup(srv.Close)

	statePath := filepath.Join(t.TempDir(), "state", "catalogue.json")
	cat := New(Options{
		StatePath: statePath,
		URL:       srv.URL,
	})
	if cat.timeout != DefaultTimeout || DefaultTimeout != 10*time.Second {
		t.Fatalf("default timeout = %v (DefaultTimeout=%v), want 10s", cat.timeout, DefaultTimeout)
	}

	mode.Store(0)
	if err := cat.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh (200): %v", err)
	}
	m, ok := cat.LookupFor(openaiDecl, nil, "gpt-refresh-test")
	if !ok {
		t.Fatalf("gpt-refresh-test missing after 200 refresh")
	}
	if m.ContextLength != 300000 || m.MaxCompletionTokens != 64000 {
		t.Errorf("limits = (%d, %d), want (300000, 64000)", m.ContextLength, m.MaxCompletionTokens)
	}
	if m.Capabilities == nil || !m.Capabilities.Tools || !m.Capabilities.StructuredOutput ||
		!m.Capabilities.Vision || !m.Capabilities.Reasoning ||
		!slices.Equal(m.Capabilities.ReasoningLevels, []string{"low", "medium", "high"}) {
		t.Errorf("capabilities = %+v", m.Capabilities)
	}
	if m, ok := cat.LookupFor(openaiDecl, nil, "gpt-status-only-deprecated"); !ok || m.Capabilities == nil || m.Capabilities.DeprecatedAt != 0 {
		t.Errorf("status-only deprecated model = %+v, present=%v; want no deprecated_at (models.dev has no such field)", m, ok)
	}
	savedAfter200, err := os.ReadFile(statePath)
	if err != nil || len(savedAfter200) == 0 {
		t.Fatalf("read %s after 200: len=%d err=%v", statePath, len(savedAfter200), err)
	}

	mode.Store(1)
	if err := cat.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh (304): %v", err)
	}
	if got, _ := ifNoneSeen.Load().(string); got != `"etag-v1"` {
		t.Errorf("If-None-Match = %q, want %q", got, `"etag-v1"`)
	}
	savedAfter304, err := os.ReadFile(statePath)
	if err != nil || string(savedAfter304) != string(savedAfter200) {
		t.Errorf("state file changed on 304")
	}
	if _, ok := cat.LookupFor(openaiDecl, nil, "gpt-refresh-test"); !ok {
		t.Errorf("gpt-refresh-test lost after 304")
	}

	mode.Store(2)
	if err := cat.Refresh(context.Background()); err == nil {
		t.Errorf("Refresh (500): expected error, got nil")
	}
	savedAfter500, err := os.ReadFile(statePath)
	if err != nil || string(savedAfter500) != string(savedAfter200) {
		t.Errorf("state file changed on 500")
	}
	if _, ok := cat.LookupFor(openaiDecl, nil, "gpt-refresh-test"); !ok {
		t.Errorf("gpt-refresh-test lost after 500")
	}

	for _, mCode := range []int32{3, 4} {
		mode.Store(mCode)
		if err := cat.Refresh(context.Background()); err == nil {
			t.Errorf("Refresh (mode %d): expected error on empty body, got nil", mCode)
		}
		savedAfterEmpty, err := os.ReadFile(statePath)
		if err != nil || string(savedAfterEmpty) != string(savedAfter200) {
			t.Errorf("state file changed on empty mode %d", mCode)
		}
		if _, ok := cat.LookupFor(openaiDecl, nil, "gpt-refresh-test"); !ok {
			t.Errorf("gpt-refresh-test lost after empty mode %d", mCode)
		}
	}

	mode.Store(6)
	if err := cat.Refresh(context.Background()); err == nil {
		t.Error("Refresh (unknown provider): expected an error, got nil")
	}
	savedAfterUnknown, err := os.ReadFile(statePath)
	if err != nil || string(savedAfterUnknown) != string(savedAfter200) {
		t.Error("state file changed on a payload with no kept provider")
	}
	if _, ok := cat.LookupFor(openaiDecl, nil, "gpt-refresh-test"); !ok {
		t.Error("gpt-refresh-test lost after an unknown-provider payload")
	}

	fastCat := New(Options{
		StatePath: statePath,
		URL:       srv.URL,
		Timeout:   50 * time.Millisecond,
	})
	mode.Store(5)
	if err := fastCat.Refresh(context.Background()); err == nil {
		t.Errorf("Refresh (timeout): expected error, got nil")
	}
	if _, ok := fastCat.LookupFor(openaiDecl, nil, "gpt-refresh-test"); !ok {
		t.Errorf("reloaded catalogue from statePath missing gpt-refresh-test after timeout")
	}
}

func TestLookupForUsesTheExtensionsProviders(t *testing.T) {
	cat := New(Options{})

	gemini, ok := cat.LookupFor(geminiDecl, nil, "gemini-4-argon")
	if !ok {
		t.Fatal("gemini-4-argon missing from the Gemini API catalogue")
	}
	if gemini.MaxCompletionTokens != 32768 {
		t.Errorf("Gemini API gemini-4-argon max output = %d, want 32768", gemini.MaxCompletionTokens)
	}

	vertex, ok := cat.LookupFor(geminiDecl, json.RawMessage(`{"vertex":{}}`), "gemini-4-argon")
	if !ok {
		t.Fatal("gemini-4-argon missing from the Vertex catalogue")
	}
	if vertex.MaxCompletionTokens != 65536 {
		t.Errorf("Vertex gemini-4-argon max output = %d, want 65536", vertex.MaxCompletionTokens)
	}

	if _, ok := cat.LookupFor(nil, nil, "devin/gpt-6-luna"); ok {
		t.Error("devin/gpt-6-luna found in another provider's models.dev section")
	}

	if _, ok := cat.LookupFor(anyDecl, nil, "gpt-6-luna"); !ok {
		t.Error("openai-compatible name-only lookup did not find gpt-6-luna")
	}
}

func TestProvidersForFollowsTheDeclaration(t *testing.T) {
	t.Parallel()
	decl := &protocol.Catalogue{
		Providers: []string{"plain"},
		When: []protocol.CatalogueWhen{
			{Setting: "first", Providers: []string{"first"}},
			{Setting: "second", Providers: []string{"second"}},
		},
	}
	cases := []struct {
		name     string
		decl     *protocol.Catalogue
		settings string
		want     []string
	}{
		{"nil declaration", nil, `{"first":{}}`, nil},
		{"any", &protocol.Catalogue{Any: true, Providers: []string{"plain"}}, `{"first":{}}`, keptProviders},
		{"plain providers without settings", decl, ``, []string{"plain"}},
		{"plain providers with other settings", decl, `{"other":{}}`, []string{"plain"}},
		{"when matching", decl, `{"first":{}}`, []string{"first"}},
		{"first matching when wins", decl, `{"second":{},"first":{}}`, []string{"first"}},
		{"later when", decl, `{"second":1}`, []string{"second"}},
		{"when with a null value", decl, `{"first":null}`, []string{"plain"}},
		{"null skips to the next when", decl, `{"first":null,"second":{}}`, []string{"second"}},
		{"setting nested deeper does not match", decl, `{"x":{"first":{}}}`, []string{"plain"}},
		{"settings that are not an object", decl, `[1]`, []string{"plain"}},
	}
	for _, c := range cases {
		if got := providersFor(c.decl, json.RawMessage(c.settings)); !slices.Equal(got, c.want) {
			t.Errorf("%s: providers %v, want %v", c.name, got, c.want)
		}
	}
}

func TestLookupForAndPriceForFindNothingWithoutADeclaration(t *testing.T) {
	t.Parallel()
	cat := New(Options{})
	if _, ok := cat.LookupFor(nil, nil, "claude-sonnet-5-5"); ok {
		t.Error("a nil declaration found a model")
	}
	if _, ok := cat.LookupFor(anthropicDecl, nil, "claude-sonnet-5-5"); !ok {
		t.Fatal("claude-sonnet-5-5 is gone from the snapshot")
	}
	if _, ok := cat.LookupFor(anyDecl, nil, "claude-sonnet-5-5"); !ok {
		t.Error("an Any declaration did not search every kept provider")
	}
	if p, ok := cat.PriceFor(nil, nil, "claude-sonnet-5-5"); ok {
		t.Errorf("a nil declaration priced a model: %+v", p)
	}
	if p, ok := cat.PriceFor(anyDecl, nil, "claude-sonnet-5-5"); ok {
		t.Errorf("an Any declaration priced a model: %+v", p)
	}
	if _, ok := cat.PriceFor(anthropicDecl, nil, "claude-sonnet-5-5"); !ok {
		t.Fatal("claude-sonnet-5-5 has no price")
	}
}

func TestPriceForFindsTheEmbeddedSnapshotsPrice(t *testing.T) {
	t.Parallel()
	cat := New(Options{})
	p, ok := cat.PriceFor(anthropicDecl, nil, "claude-sonnet-5-5")
	if !ok {
		t.Fatal("claude-sonnet-5-5 has no price")
	}
	if p.Model != "claude-sonnet-5-5" || p.Source != usage.SourceModelsDev || p.Input != 2 || p.Output != 10 ||
		p.CacheRead == nil || *p.CacheRead != 0.1 || p.CacheWrite == nil || *p.CacheWrite != 2.5 || p.Reasoning != nil || len(p.Tiers) != 0 {
		t.Fatalf("price %+v", p)
	}
}

func TestPriceForFindsTheBaseModelOfADatedOrOneMillionContextForm(t *testing.T) {
	t.Parallel()
	cat := New(Options{})
	base, _ := cat.PriceFor(anthropicDecl, nil, "claude-sonnet-5-5")
	for _, id := range []string{
		"claude-sonnet-5-5-20260101",
		"claude-sonnet-5-5[1m]",
		"claude-sonnet-5-5-20260101[1m]",
		"Claude-Sonnet-5-5",
		" claude-sonnet-5-5 ",
		"models/claude-sonnet-5-5",
	} {
		p, ok := cat.PriceFor(anthropicDecl, nil, id)
		if !ok || p.Model != base.Model || p.Input != base.Input || p.Output != base.Output {
			t.Errorf("%q: price %+v, found %v", id, p, ok)
		}
	}
	if p, ok := cat.PriceFor(anthropicDecl, nil, "claude-haiku-4-5-20251001"); !ok || p.Input != 1 || p.Output != 5 {
		t.Errorf("claude-haiku-4-5-20251001: price %+v, found %v", p, ok)
	}
}

func TestPriceForFindsTheBaseModelOfAnEffortOrThinkingForm(t *testing.T) {
	t.Parallel()
	cat := New(Options{})
	decl := &protocol.Catalogue{Providers: []string{"anthropic", "google"}}
	for id, want := range map[string]string{
		"claude-opus-5-5-high":     "claude-opus-5-5",
		"claude-opus-4-6-thinking": "claude-opus-4-6",
		"claude-sonnet-4-6":        "claude-sonnet-4-6",
		"gemini-3.8-flash-high":    "gemini-3.8-flash",
		"gemini-3.8-flash-low":     "gemini-3.8-flash",
	} {
		base, ok := cat.PriceFor(decl, nil, want)
		if !ok {
			t.Fatalf("%s has no price in the snapshot", want)
		}
		p, ok := cat.PriceFor(decl, nil, id)
		if !ok || p.Model != base.Model || p.Input != base.Input || p.Output != base.Output {
			t.Errorf("%s: price %+v, found %v; want %s's %+v", id, p, ok, want, base)
		}
	}
	for _, id := range []string{"-high", "gpt-oss-120b-medium", "gemini-3-flash"} {
		if p, ok := cat.PriceFor(decl, nil, id); ok {
			t.Errorf("%s: priced %+v", id, p)
		}
	}
}

func TestPriceForGivesNoPriceWhereThereIsNoneToGive(t *testing.T) {
	t.Parallel()
	cat := New(Options{})
	cases := []struct {
		decl  *protocol.Catalogue
		model string
	}{
		{anyDecl, "claude-sonnet-5-5"},
		{anyDecl, "gpt-6-sol"},
		{anthropicDecl, "claude-no-such-model"},
		{anthropicDecl, ""},
		{anthropicDecl, "  "},
		{xaiDecl, "grok-imagine-image"},
		{nil, "claude-sonnet-5-5"},
		{openaiDecl, "claude-sonnet-5-5"},
	}
	for _, c := range cases {
		if p, ok := cat.PriceFor(c.decl, nil, c.model); ok {
			t.Errorf("%+v %q: price %+v", c.decl, c.model, p)
		}
	}
	if _, ok := cat.LookupFor(xaiDecl, nil, "grok-imagine-image"); !ok {
		t.Fatal("grok-imagine-image is gone from the snapshot, so it no longer shows a model without a cost")
	}
}

func TestPriceForReadsContextTiersAndHandsOutACopy(t *testing.T) {
	t.Parallel()
	cat := New(Options{})
	p, ok := cat.PriceFor(openaiDecl, nil, "gpt-6-sol")
	if !ok || p.Input != 2 || p.Output != 10 || len(p.Tiers) != 1 {
		t.Fatalf("price %+v, found %v", p, ok)
	}
	tier := p.Tiers[0]
	if tier.Above != 272000 || tier.Input != 4 || tier.Output != 15 || tier.CacheRead == nil || *tier.CacheRead != 0.4 || tier.CacheWrite == nil || *tier.CacheWrite != 5 {
		t.Fatalf("tier %+v", tier)
	}
	p.Tiers[0].Above = 1
	if again, _ := cat.PriceFor(openaiDecl, nil, "gpt-6-sol"); again.Tiers[0].Above != 272000 {
		t.Fatalf("a caller changed the catalogue's tier: %+v", again.Tiers)
	}
}

func TestPriceForUsesTheVertexProviderForAVertexAccount(t *testing.T) {
	t.Parallel()
	cat := New(Options{})
	if _, ok := cat.PriceFor(geminiDecl, nil, "gemini-3.1-pro-preview"); !ok {
		t.Error("Gemini API price missing")
	}
	if p, ok := cat.PriceFor(geminiDecl, json.RawMessage(`{"vertex":{}}`), "gemini-3.1-pro-preview"); !ok || p.Input != 2 {
		t.Errorf("Vertex price %+v, found %v", p, ok)
	}
	if _, ok := cat.PriceFor(geminiDecl, nil, "claude-haiku-5-5@default"); ok {
		t.Error("a Gemini API account got a Vertex-only model's price")
	}
	if _, ok := cat.PriceFor(geminiDecl, json.RawMessage(`{"vertex":{}}`), "claude-haiku-5-5@default"); !ok {
		t.Error("Vertex-only model has no price for a Vertex account")
	}
}

func TestRefreshReplacesPricesAndTheStateFileKeepsThem(t *testing.T) {
	t.Parallel()
	const body = `{
		"anthropic": {"models": {
			"claude-sonnet-5-5": {
				"limit": {"context": 200000, "output": 64000},
				"cost": {"input": 7, "output": 21, "cache_read": 0.7, "reasoning": 30,
					"tiers": [
						{"input": 14, "output": 42, "cache_read": 1.4, "tier": {"type": "context", "size": 100000}},
						{"input": 99, "output": 99, "tier": {"type": "time", "size": 5}},
						{"input": 98, "output": 98, "tier": {"type": "context", "size": 0}},
						{"input": -1, "output": 98, "tier": {"type": "context", "size": 300000}},
						{"output": 98, "tier": {"type": "context", "size": 400000}}
					]}
			},
			"claude-refresh-free": {"limit": {"context": 1000, "output": 100}},
			"claude-refresh-no-output": {"limit": {"context": 1000, "output": 100}, "cost": {"input": 1}},
			"claude-refresh-negative": {"limit": {"context": 1000, "output": 100}, "cost": {"input": 1, "output": -2}},
			"claude-refresh-new": {"limit": {"context": 1000, "output": 100}, "cost": {"input": 0, "output": 0}}
		}}
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"etag-prices"`)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	statePath := filepath.Join(t.TempDir(), "catalogue.json")
	cat := New(Options{StatePath: statePath, URL: srv.URL})
	if before, _ := cat.PriceFor(anthropicDecl, nil, "claude-sonnet-5-5"); before.Input != 2 {
		t.Fatalf("before the refresh: %+v", before)
	}
	if err := cat.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	check := func(label string, c *Catalogue) {
		t.Helper()
		p, ok := c.PriceFor(anthropicDecl, nil, "claude-sonnet-5-5")
		if !ok || p.Input != 7 || p.Output != 21 || p.CacheRead == nil || *p.CacheRead != 0.7 || p.CacheWrite != nil ||
			p.Reasoning == nil || *p.Reasoning != 30 {
			t.Fatalf("%s: price %+v, found %v", label, p, ok)
		}
		if len(p.Tiers) != 1 || p.Tiers[0].Above != 100000 || p.Tiers[0].Input != 14 || p.Tiers[0].Output != 42 ||
			p.Tiers[0].CacheRead == nil || *p.Tiers[0].CacheRead != 1.4 {
			t.Fatalf("%s: tiers %+v, want the one valid context tier", label, p.Tiers)
		}
		for _, id := range []string{"claude-refresh-free", "claude-refresh-no-output", "claude-refresh-negative"} {
			if p, ok := c.PriceFor(anthropicDecl, nil, id); ok {
				t.Errorf("%s: %s priced %+v", label, id, p)
			}
		}
		if p, ok := c.PriceFor(anthropicDecl, nil, "claude-refresh-new"); !ok || p.Input != 0 || p.Output != 0 {
			t.Errorf("%s: a free model: price %+v, found %v", label, p, ok)
		}
		if p, ok := c.PriceFor(anthropicDecl, nil, "claude-haiku-4-5"); !ok || p.Input != 1 {
			t.Errorf("%s: a model the refresh did not mention lost its embedded price: %+v, found %v", label, p, ok)
		}
	}
	check("after the refresh", cat)
	check("after a restart from the state file", New(Options{StatePath: statePath}))
}

func TestRefreshKeepsTheKeysInstalledProvidersDeclare(t *testing.T) {
	t.Parallel()
	const body = `{
		"anthropic": {"models": {"claude-sonnet-5-5": {"limit": {"context": 200000, "output": 64000}, "cost": {"input": 7, "output": 21}}}},
		"acme-ai": {"models": {"acme-large": {"limit": {"context": 64000, "output": 8000}, "cost": {"input": 3, "output": 9}}}},
		"other-ai": {"models": {"other-large": {"limit": {"context": 64000, "output": 8000}, "cost": {"input": 5, "output": 15}}}}
	}`
	var etagsSent []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		etagsSent = append(etagsSent, r.Header.Get("If-None-Match"))
		mu.Unlock()
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	statePath := filepath.Join(t.TempDir(), "catalogue.json")
	var declared atomic.Value
	declared.Store([]string{})
	declare := func(keys ...string) { declared.Store(keys) }
	opts := Options{StatePath: statePath, URL: srv.URL, Declared: func() []string { return slices.Clone(declared.Load().([]string)) }}
	acme := &protocol.Catalogue{Providers: []string{"acme-ai"}}
	acmeWhen := &protocol.Catalogue{Providers: []string{"anthropic"}, When: []protocol.CatalogueWhen{{Setting: "region", Providers: []string{"acme-ai"}}}}

	cat := New(opts)
	if err := cat.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p, ok := cat.PriceFor(acme, nil, "acme-large"); ok {
		t.Fatalf("with no provider declaring acme-ai: price %+v", p)
	}
	if cat.Stale(time.Now()) {
		t.Fatal("stale right after a refresh with nothing more declared")
	}

	declare("acme-ai", "anthropic", "acme-ai")
	if !cat.Stale(time.Now()) {
		t.Fatal("not stale once a provider declares a key the catalogue never asked for")
	}
	if err := cat.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	sent := slices.Clone(etagsSent)
	mu.Unlock()
	if len(sent) != 2 || sent[1] != "" {
		t.Fatalf("If-None-Match sent %q, want none on the refresh that asks for a new key, so the reply is not 304", sent)
	}
	check := func(label string, c *Catalogue) {
		t.Helper()
		if p, ok := c.PriceFor(acme, nil, "acme-large"); !ok || p.Input != 3 || p.Output != 9 {
			t.Errorf("%s: acme-large price %+v, found %v", label, p, ok)
		}
		if m, ok := c.LookupFor(acmeWhen, json.RawMessage(`{"region":"eu"}`), "acme-large"); !ok || m.ContextLength != 64000 {
			t.Errorf("%s: acme-large through a when declaration: %+v, found %v", label, m, ok)
		}
		if p, ok := c.PriceFor(&protocol.Catalogue{Providers: []string{"other-ai"}}, nil, "other-large"); ok {
			t.Errorf("%s: a key no provider declares was kept: %+v", label, p)
		}
		if p, ok := c.PriceFor(anthropicDecl, nil, "claude-sonnet-5-5"); !ok || p.Input != 7 {
			t.Errorf("%s: a built-in key lost its price: %+v, found %v", label, p, ok)
		}
	}
	check("after the refresh", cat)
	restarted := New(opts)
	check("after a restart from the state file", restarted)
	if restarted.Stale(time.Now()) {
		t.Error("stale after a restart although the saved catalogue asked for every declared key")
	}
	if err := restarted.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	sent = slices.Clone(etagsSent)
	mu.Unlock()
	if sent[len(sent)-1] != `"v1"` {
		t.Errorf("If-None-Match sent %q, want the saved ETag once every declared key was asked for", sent)
	}
	check("after a 304", restarted)
}

func TestPriceForAnthropicHasAOneHourCacheWriteAtTwiceInput(t *testing.T) {
	t.Parallel()
	cat := New(Options{})
	p, ok := cat.PriceFor(anthropicDecl, nil, "claude-sonnet-5-5")
	if !ok || p.CacheWrite == nil || p.CacheWrite1h == nil || *p.CacheWrite1h != 4 || p.Input != 2 {
		t.Fatalf("claude-sonnet-5-5: %+v, found %v; want a one-hour write at 4, twice its input of 2", p, ok)
	}
	google := &protocol.Catalogue{Providers: []string{"google"}}
	if p, ok := cat.PriceFor(google, nil, "gemini-3.8-flash"); !ok || p.CacheWrite1h != nil {
		t.Errorf("gemini-3.8-flash: %+v, found %v; want no one-hour write rate", p, ok)
	}
}

func TestVendorPriceExamples(t *testing.T) {
	cat := New(Options{})
	for _, x := range []struct {
		decl            *protocol.Catalogue
		model           string
		in, out, cached int64
		want            float64
	}{
		{openaiDecl, "gpt-6.2-sol", 300000, 10000, 100000, .97},
		{geminiDecl, "gemini-3.8-flash", 10000, 2000, 0, .015},
		{xaiDecl, "grok-4.7", 200000, 1000, 0, .812},
		{metaDecl, "muse-wonder-1.0", 12000, 1000, 2000, .0604},
		{moonshotDecl, "kimi-k2.7-code", 12000, 1000, 2000, .01388},
	} {
		p, ok := cat.PriceFor(x.decl, nil, x.model)
		if !ok {
			t.Errorf("no price for %s", x.model)
			continue
		}
		got, _, _ := p.Cost(usage.Tokens{Input: &x.in, Output: &x.out, Cached: &x.cached})
		if got != x.want {
			t.Errorf("%s got %v want %v", x.model, got, x.want)
		}
	}
}
