package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

func listAccountModels(t *testing.T, accountID, body string) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/codex/models" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	})))
	defer srv.Close()
	settings, _ := json.Marshal(map[string]string{"base_url": srv.URL + "/backend-api/codex"})
	cred := subscriptionWith(idTokenWithPlan("plus"))
	if _, err := listModels(context.Background(), sdk.ModelsCall{
		Account: protocol.Account{ID: accountID, Settings: settings, Credential: cred},
	}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("the account's list was read %d times, want 1", calls.Load())
	}
}

func chatWith(t *testing.T, model, extra string) llm.Request {
	t.Helper()
	parsed, err := openaichat.ParseRequest([]byte(`{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]` + extra + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return overProtocol(t, parsed)
}

func TestShapingFollowsTheAccountsEntries(t *testing.T) {
	const acct = "entries-a"
	listAccountModels(t, acct, `{"models":[
		{"slug":"codex-live-preview","display_name":"Live","context_window":272000,"input_modalities":["text"],
		 "supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"}],
		 "service_tiers":[{"id":"priority","name":"Fast"},{"id":"flex","name":"Flex"}],
		 "support_verbosity":true}]}`)

	if got := modelEffortLevels(acct, "codex-live-preview"); !slices.Equal(got, []string{"low", "medium"}) {
		t.Errorf("reasoning levels of the account's model: %q", got)
	}
	if got := modelEffortLevels("entries-other", "codex-live-preview"); got != nil {
		t.Errorf("another account got the first account's levels: %q", got)
	}

	ur, err := buildRequest(chatWith(t, "codex-live-preview", `,"reasoning_effort":"high"`), acct, settings{}, account{token: "sk-test"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Reasoning struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
	}
	if err := json.Unmarshal(ur.body, &body); err != nil || body.Reasoning.Effort != "medium" {
		t.Errorf("effort sent: %q (%v), want medium: %s", body.Reasoning.Effort, err, ur.body)
	}

	req := chatWith(t, "codex-live-preview", `,"service_tier":"flex","verbosity":"low"`)
	narrowed, losses := narrowToModel(acct, req)
	if narrowed.Options.ServiceTier != "flex" || narrowed.Options.Verbosity != "low" || len(losses) != 0 {
		t.Errorf("narrowed to the account's entry: tier %q, verbosity %q, losses %+v", narrowed.Options.ServiceTier, narrowed.Options.Verbosity, losses)
	}
	narrowed, losses = narrowToModel("entries-other", req)
	if narrowed.Options.ServiceTier != "" || narrowed.Options.Verbosity != "" || len(losses) != 2 {
		t.Errorf("narrowed for an account without the entry: tier %q, verbosity %q, losses %+v", narrowed.Options.ServiceTier, narrowed.Options.Verbosity, losses)
	}
}

func TestShapingKeepsTheTemplateWhereTheEntryIsSilent(t *testing.T) {
	const acct = "entries-b"
	listAccountModels(t, acct, `{"models":[{"slug":"gpt-6.1-sol","display_name":"Sol","context_window":500000,"input_modalities":["text"]}]}`)
	want := catalogLevels(t, "gpt-6.1-sol")
	if got := modelEffortLevels(acct, "gpt-6.1-sol"); !slices.Equal(got, want) {
		t.Errorf("levels of an entry that carries none: %q, want the template's %q", got, want)
	}
	if e := catalogEntryOf(acct, "gpt-6.1-sol"); !slices.Contains(e.tiers, "priority") || !e.verbosity {
		t.Errorf("tiers and verbosity of an entry that carries none: %+v, want the template's", e)
	}
}

func TestShapingTakesTheLatestList(t *testing.T) {
	const acct = "entries-c"
	listAccountModels(t, acct, `{"models":[{"slug":"codex-live-preview","supported_reasoning_levels":[{"effort":"low"}],"service_tiers":[{"id":"priority"}]}]}`)
	listAccountModels(t, acct, `{"models":[{"slug":"codex-live-preview","supported_reasoning_levels":[{"effort":"high"}],"service_tiers":[]}]}`)
	if got := modelEffortLevels(acct, "codex-live-preview"); !slices.Equal(got, []string{"high"}) {
		t.Errorf("levels after the second list: %q, want [high]", got)
	}
	if e := catalogEntryOf(acct, "codex-live-preview"); len(e.tiers) != 0 {
		t.Errorf("tiers after the second list: %q, want none", e.tiers)
	}
}

func TestShapingWithoutAListUsesTheTemplates(t *testing.T) {
	want := catalogLevels(t, "gpt-6.1-sol")
	if got := modelEffortLevels("entries-never-listed", "GPT-6.1-Sol"); !slices.Equal(got, want) {
		t.Errorf("levels with no list read: %q, want %q", got, want)
	}
	if got := modelEffortLevels("entries-never-listed", "codex-live-preview"); got != nil {
		t.Errorf("levels of a model nothing describes: %q", got)
	}
}
