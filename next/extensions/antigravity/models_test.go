package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const modelsPath = "/v1internal:fetchAvailableModels"

func modelIDs(t *testing.T, srv *agtest.Server, accountID string, status int, body string) (ids []string, list *protocol.ModelList) {
	t.Helper()
	if status != 0 {
		srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != modelsPath {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			io.WriteString(w, body)
			return true
		}
	}
	access, refresh := srv.Grant()
	list, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{ID: accountID, Settings: srv.Settings(), Credential: signedIn(access, refresh)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list.Models {
		ids = append(ids, m.ID)
	}
	slices.Sort(ids)
	return ids, list
}

func TestListModels(t *testing.T) {
	srv := agtest.New(t)
	ids, list := modelIDs(t, srv, "corpus", 0, "")
	if want := []string{"claude-sonnet-5-5-high", "gemini-3.8-flash-high"}; !slices.Equal(ids, want) {
		t.Errorf("models %v, want %v", ids, want)
	}
	if list.OwnedBy != "antigravity" {
		t.Errorf("owned_by %q, want antigravity", list.OwnedBy)
	}
	want := protocol.Model{
		ID: "gemini-3.8-flash-high", DisplayName: "Gemini 3.8 Flash", Description: "Gemini 3.8 Flash (High)", OwnedBy: "antigravity",
		ContextLength: 1048576, MaxCompletionTokens: 65536,
		InputModalities: []string{"text", "image", "audio", "video"}, OutputModalities: []string{"text"},
	}
	if got := list.Models[1]; !reflect.DeepEqual(got, want) {
		t.Errorf("gemini-3.8-flash-high is %+v, want %+v", got, want)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Path != modelsPath {
		t.Fatalf("requests %+v, want one to %s", reqs, modelsPath)
	}
	if string(reqs[0].Body) != `{"project":"`+agtest.Project+`"}` || reqs[0].Header.Get("User-Agent") != userAgentFor(fallbackVersion) ||
		reqs[0].Header.Get("Content-Type") != "application/json" || reqs[0].Header.Get("Authorization") == "" {
		t.Errorf("request %s, headers %v", reqs[0].Body, reqs[0].Header)
	}

	all := `{"models":{"some-unknown-model":{},"claude-opus-4-6-thinking":{},"claude-sonnet-4-6":{},"claude-opus-5-5-high":{},` +
		`"claude-sonnet-5-5-high":{},"gemini-4-argon-high":{},"gemini-3.8-flash-high":{},"gemini-3-flash":{},` +
		`"gemini-3.1-flash-image":{},"gpt-oss-120b-medium":{},"gemini-3.1-flash-lite":{},"gemini-3.5-flash-lite":{}}}`
	ids, _ = modelIDs(t, agtest.New(t), "all", 200, all)
	if len(ids) != 11 || slices.Contains(ids, "some-unknown-model") {
		t.Errorf("models %v, want the 11 catalog models", ids)
	}

	ids, _ = modelIDs(t, agtest.New(t), "case", 200, `{"models":{"CLAUDE-OPUS-4-6-THINKING":{},"claude-sonnet-4-6":{}," claude-opus-5-5-high ":{}}}`)
	if want := []string{"claude-opus-4-6-thinking", "claude-opus-5-5-high", "claude-sonnet-4-6"}; !slices.Equal(ids, want) {
		t.Errorf("models %v, want %v", ids, want)
	}

	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"server error":     {500, `{"error":{"code":500}}`},
		"unauthenticated":  {401, `{"error":{"code":401}}`},
		"forbidden":        {403, `{"error":{"code":403}}`},
		"not found":        {404, `{"error":{"code":404}}`},
		"not JSON":         {200, `not json`},
		"no models object": {200, `{"webSearchModelIds":["gemini-3-flash"]}`},
		"null models":      {200, `{"models":null}`},
	} {
		ids, list := modelIDs(t, agtest.New(t), "builtin-"+name, tc.status, tc.body)
		if len(ids) != len(catalog) || list.From != protocol.ModelListFromExtension {
			t.Errorf("%s: %d models from %q, want the %d built-in models from %q", name, len(ids), list.From, len(catalog), protocol.ModelListFromExtension)
		}
	}

	ids, list = modelIDs(t, agtest.New(t), "empty", 200, `{"models":{}}`)
	if len(ids) != 0 || list.From != protocol.ModelListFromAccount {
		t.Errorf("empty models list: %v from %q, want none from %q", ids, list.From, protocol.ModelListFromAccount)
	}
	if _, list := modelIDs(t, agtest.New(t), "from", 0, ""); list.From != protocol.ModelListFromAccount {
		t.Errorf("a pulled list is from %q, want %q", list.From, protocol.ModelListFromAccount)
	}
}

func TestListModelsWithoutLoginIsEmpty(t *testing.T) {
	srv := agtest.New(t)
	list, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{ID: "none", Settings: srv.Settings()}})
	if err != nil || len(list.Models) != 0 || len(srv.Requests()) != 0 {
		t.Errorf("list %+v, err %v, %d requests; want an empty list and no request", list, err, len(srv.Requests()))
	}
}

func TestListModelsIsTheReply(t *testing.T) {
	srv := agtest.New(t)
	srv.Models = map[string]map[string]any{
		"gemini-5-nova": {
			"displayName": "Gemini 5 Nova (High)", "maxTokens": 2000000, "maxOutputTokens": 99000, "supportsImages": true, "supportsVideo": true,
			"model": "MODEL_PLACEHOLDER_M999", "apiProvider": "API_PROVIDER_GOOGLE_GEMINI", "quotaInfo": map[string]any{"remainingFraction": 0.5},
		},
		"Claude-Fresh-1":         {"displayName": "Claude Fresh 1", "model": "MODEL_PLACEHOLDER_M1", "apiProvider": "API_PROVIDER_ANTHROPIC_VERTEX"},
		"gemini-3.8-flash-high":  {"displayName": "Renamed Flash", "maxTokens": 500, "maxOutputTokens": 7},
		"claude-sonnet-5-5-high": {},
		"claude-opus-5-5-high":   {"isInternal": true, "displayName": "Claude Opus 5.5 (High)"},
		"gemini-3-flash":         {"disabled": true, "displayName": "Gemini 3 Flash"},
		"chat_20706":             {"maxTokens": 1000},
		"tab_flash_lite_preview": {"supportsImages": true},
		"   ":                    {"displayName": "Blank"},
		"image-only":             {"displayName": "  ", "supportsImages": true},
	}
	_, list := modelIDs(t, srv, "reply", 0, "")
	got := map[string]protocol.Model{}
	var order []string
	for _, m := range list.Models {
		got[m.ID] = m
		order = append(order, m.ID)
	}
	if want := []string{"claude-fresh-1", "claude-sonnet-5-5-high", "gemini-3.8-flash-high", "gemini-5-nova"}; !slices.Equal(order, want) {
		t.Fatalf("models %v, want %v", order, want)
	}
	if list.From != protocol.ModelListFromAccount {
		t.Errorf("from %q, want %q", list.From, protocol.ModelListFromAccount)
	}
	wantNova := protocol.Model{
		ID: "gemini-5-nova", DisplayName: "Gemini 5 Nova (High)", Description: "Gemini 5 Nova (High)", OwnedBy: "antigravity",
		ContextLength: 2000000, MaxCompletionTokens: 99000,
		InputModalities: []string{"text", "image", "video"}, OutputModalities: []string{"text"},
	}
	if !reflect.DeepEqual(got["gemini-5-nova"], wantNova) {
		t.Errorf("gemini-5-nova is %+v, want %+v", got["gemini-5-nova"], wantNova)
	}
	wantFresh := protocol.Model{
		ID: "claude-fresh-1", DisplayName: "Claude Fresh 1", Description: "Claude Fresh 1", OwnedBy: "antigravity",
		InputModalities: []string{"text"}, OutputModalities: []string{"text"},
	}
	if !reflect.DeepEqual(got["claude-fresh-1"], wantFresh) {
		t.Errorf("claude-fresh-1 is %+v, want %+v", got["claude-fresh-1"], wantFresh)
	}
	renamed := got["gemini-3.8-flash-high"]
	if renamed.DisplayName != "Renamed Flash" || renamed.Description != "Gemini 3.8 Flash (High)" || renamed.ContextLength != 500 || renamed.MaxCompletionTokens != 7 ||
		!slices.Equal(renamed.InputModalities, []string{"text", "image", "audio", "video"}) {
		t.Errorf("gemini-3.8-flash-high is %+v, want the reply's name and limits over the catalog's, and the catalog's description and modalities", renamed)
	}
	var builtin protocol.Model
	for _, m := range catalog {
		if m.ID == "claude-sonnet-5-5-high" {
			builtin = m
		}
	}
	if !reflect.DeepEqual(got["claude-sonnet-5-5-high"], builtin) {
		t.Errorf("claude-sonnet-5-5-high is %+v, want the catalog's %+v for an entry with no fields", got["claude-sonnet-5-5-high"], builtin)
	}
}

func TestListModelsLimits(t *testing.T) {
	srv := agtest.New(t)
	many := map[string]map[string]any{}
	for i := range maxModelIDs + 1 {
		many[fmt.Sprintf("m-%d", i)] = map[string]any{"displayName": "m"}
	}
	srv.Models = many
	if ids, list := modelIDs(t, srv, "many", 0, ""); len(ids) != len(catalog) || list.From != protocol.ModelListFromExtension {
		t.Errorf("a reply of %d models gave %d from %q, want the built-in list", len(many), len(ids), list.From)
	}
	srv = agtest.New(t)
	srv.Models = map[string]map[string]any{strings.Repeat("x", maxModelIDLen+1): {"displayName": "long"}, strings.Repeat("y", maxModelIDLen): {"displayName": "fits"}}
	if ids, _ := modelIDs(t, srv, "long", 0, ""); len(ids) != 1 || len(ids[0]) != maxModelIDLen {
		t.Errorf("models %v, want only the id of %d characters", ids, maxModelIDLen)
	}
}

func TestListModelsKeepsLastList(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	srv := agtest.New(t)
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "keep", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	list := func() []string {
		l, err := listModels(context.Background(), sdk.ModelsCall{Account: account})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, m := range l.Models {
			ids = append(ids, m.ID)
		}
		slices.Sort(ids)
		return ids
	}
	if got := list(); len(got) != 2 {
		t.Fatalf("first list %v", got)
	}
	srv.Revoke(access)
	if got := list(); !slices.Equal(got, []string{"claude-sonnet-5-5-high", "gemini-3.8-flash-high"}) {
		t.Errorf("list after a refused request %v, want the last one", got)
	}
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != modelsPath {
			return false
		}
		json.NewEncoder(w).Encode(map[string]any{"models": map[string]any{}})
		return true
	}
	clock = clock.Add(lastModelRetry)
	if got := list(); len(got) != 0 {
		t.Errorf("list after an empty reply %v, want none", got)
	}
}

func TestListModelsDropsOldLists(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)

	srv := agtest.New(t)
	access, refresh := srv.Grant()
	call := func(id string) []protocol.Model {
		l, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{ID: id, Settings: srv.Settings(), Credential: signedIn(access, refresh)}})
		if err != nil {
			t.Fatal(err)
		}
		return l.Models
	}
	if len(call("old-a")) != 2 || len(call("old-b")) != 2 {
		t.Fatal("first lists are not the corpus's two models")
	}
	srv.Revoke(access)
	clock = clock.Add(lastModelsTTL - time.Minute)
	if len(call("old-a")) != 2 {
		t.Error("a list used within lastModelsTTL was not kept")
	}
	clock = clock.Add(2 * time.Minute)
	call("other")
	lastMu.Lock()
	var kept []string
	for k, v := range lastModels {
		if v.pulled {
			kept = append(kept, strings.SplitN(k, "\x00", 2)[0])
		}
	}
	lastMu.Unlock()
	if !slices.Equal(kept, []string{"old-a"}) {
		t.Errorf("pulled lists kept for %v, want old-a's only", kept)
	}
	if got := call("old-b"); len(got) != len(catalog) {
		t.Errorf("old-b after lastModelsTTL unused: %d models, want the %d built-in ones", len(got), len(catalog))
	}
	clock = clock.Add(lastModelsTTL + time.Minute)
	if got := call("old-a"); len(got) != len(catalog) {
		t.Errorf("list after lastModelsTTL unused: %d models, want the %d built-in ones", len(got), len(catalog))
	}
}

func useModelsClock(t *testing.T, clock *time.Time) {
	t.Helper()
	reset := func() {
		lastMu.Lock()
		lastModels = map[string]*keptList{}
		lastMu.Unlock()
	}
	reset()
	modelsNow = func() time.Time { return *clock }
	t.Cleanup(func() {
		modelsNow = time.Now
		reset()
	})
}

func TestListModelsReadsTheRecordedReply(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	srv := agtest.New(t)
	srv.ModelsReply = agtest.RecordedModels
	ids, list := modelIDs(t, srv, "recorded", 0, "")
	want := []string{"claude-opus-4-6-thinking", "claude-opus-5-5-high", "gemini-3.1-flash-image", "gemini-3.1-flash-lite",
		"gemini-3.8-flash-high", "gemini-3.8-flash-low", "gemini-4-argon-high", "gpt-oss-120b-medium"}
	if !slices.Equal(ids, want) {
		t.Fatalf("models %v, want %v (no internal or deprecated models, no models/ prefix)", ids, want)
	}
	byID := map[string]protocol.Model{}
	for _, m := range list.Models {
		byID[m.ID] = m
	}
	if got := byID["gemini-3.1-flash-image"].OutputModalities; !slices.Contains(got, "image") {
		t.Errorf("image model output modalities %v, want image", got)
	}
	if got := byID["claude-opus-5-5-high"]; got.MaxCompletionTokens != 128000 || got.ContextLength != 1000000 {
		t.Errorf("claude-opus-5-5-high limits %d/%d, want 1000000/128000", got.ContextLength, got.MaxCompletionTokens)
	}

	meta := func(model string) modelMeta {
		return metaFor("recorded", agtest.Project, srv.URL, model)
	}
	if got := meta("claude-opus-4-6-thinking"); got.MaxOutputTokens != 64000 || !got.Thinking || got.WebSearch || got.Image {
		t.Errorf("claude-opus-4-6-thinking meta %+v", got)
	}
	if got := meta("gemini-3.8-flash-low"); got.ThinkingBudget != 1000 || got.MinThinkingBudget != 32 || !got.Thinking {
		t.Errorf("gemini-3.8-flash-low meta %+v, want budget 1000, minimum 32", got)
	}
	if got := meta("GEMINI-3.1-FLASH-LITE"); !got.WebSearch {
		t.Errorf("gemini-3.1-flash-lite meta %+v, want web search from webSearchModelIds", got)
	}
	if got := meta("gemini-3.1-flash-image"); !got.Image {
		t.Errorf("gemini-3.1-flash-image meta %+v, want image from imageGenerationModelIds", got)
	}
	if got := metaFor("someone-else", agtest.Project, srv.URL, "claude-opus-5-5-high"); got.MaxOutputTokens != 128000 {
		t.Errorf("an account with no pulled list gets %+v, want the built-in list's 128000", got)
	}
}

func TestListModelsBacksOffAfterAFailure(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	jitter = func() float64 { return 1 }
	t.Cleanup(func() { jitter = rand.Float64 })

	srv := agtest.New(t)
	asks := 0
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != modelsPath {
			return false
		}
		asks++
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
	access, refresh := srv.Grant()
	call := func() *protocol.ModelList {
		l, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{ID: "backoff", Settings: srv.Settings(), Credential: signedIn(access, refresh)}})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	for i, wait := range []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		if l := call(); l.From != protocol.ModelListFromExtension || asks != i+1 {
			t.Fatalf("failure %d: list from %q after %d asks, want the built-in list after %d", i+1, l.From, asks, i+1)
		}
		clock = clock.Add(wait - time.Second)
		call()
		if asks != i+1 {
			t.Fatalf("asked again %s after failure %d, want to wait %s", wait-time.Second, i+1, wait)
		}
		clock = clock.Add(time.Second)
	}
	srv.Answer = nil
	if l := call(); l.From != protocol.ModelListFromAccount {
		t.Errorf("after the upstream recovered the list is from %q, want the account", l.From)
	}
	clock = clock.Add(time.Second)
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == modelsPath {
			asks++
		}
		return false
	}
	before := asks
	call()
	if asks != before+1 {
		t.Errorf("a pull right after a good one was held back; a success must clear the wait")
	}
}

func TestListModelsKeepsABoundedNumberOfLists(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	srv := agtest.New(t)
	access, refresh := srv.Grant()
	for i := range maxKeptLists + 10 {
		clock = clock.Add(time.Second)
		if _, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{ID: fmt.Sprintf("acct-%d", i), Settings: srv.Settings(), Credential: signedIn(access, refresh)}}); err != nil {
			t.Fatal(err)
		}
	}
	lastMu.Lock()
	n := len(lastModels)
	_, first := lastModels[listKey("acct-0", agtest.Project, srv.URL)]
	_, last := lastModels[listKey(fmt.Sprintf("acct-%d", maxKeptLists+9), agtest.Project, srv.URL)]
	lastMu.Unlock()
	if n != maxKeptLists || first || !last {
		t.Errorf("%d lists kept (first %v, last %v), want %d with the oldest gone", n, first, last, maxKeptLists)
	}
}
