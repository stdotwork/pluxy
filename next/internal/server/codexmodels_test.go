package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type catalogCredentials struct{ renewals int }

func (c *catalogCredentials) Credential(context.Context, string, string) (*protocol.Credential, uint64, *llm.Error) {
	c.renewals++
	return nil, 0, &llm.Error{Code: llm.CodeAuth, Message: "credential renewal called"}
}
func (*catalogCredentials) Rejected(context.Context, string, uint64) bool { return false }
func (*catalogCredentials) StoredCredential(string, string) (*protocol.Credential, *llm.Error) {
	return &protocol.Credential{Kind: protocol.CredentialOAuth}, nil
}

func declaresCodexModels(extensions ...string) func(string) protocol.Info {
	return func(ext string) protocol.Info {
		if slices.Contains(extensions, ext) {
			return protocol.Info{ID: ext, ModelLists: []string{"codex.models"}}
		}
		return protocol.Info{ID: ext}
	}
}

func catalogGET(t *testing.T, g *Generation, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "/v1/models?client_version=0.153.0", nil)
	r.Header.Set("Authorization", "Bearer k")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	NewHandler(fixedSource{g}, nil).ServeHTTP(w, r)
	return w
}

func catalogGeneration(t *testing.T, accounts []route.Account) (*Generation, *route.State, *[]string, *catalogCredentials) {
	t.Helper()
	state := route.NewState()
	var attempts []string
	gen := func(_ context.Context, _ string, a protocol.Account, _ llm.Request) route.Stream {
		attempts = append(attempts, a.ID)
		return &events{evs: []llm.Event{{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{}}, {Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}}}
	}
	router, err := route.New(route.Config{MaxAttempts: 1}, accounts, gen, state)
	if err != nil {
		t.Fatal(err)
	}
	creds := &catalogCredentials{}
	router.UseCredentials(creds)
	router.UseCatalog(func(context.Context, route.Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return &protocol.ModelList{Models: []protocol.Model{
			{ID: "gpt-6.1-sol", Native: &protocol.NativeModel{Format: protocol.NativeModelsCodex, Entry: json.RawMessage(`{"slug":"gpt-6.1-sol"}`)}},
			{ID: "gpt-no-entry"},
		}}, nil
	})
	store, err := usage.Open(usage.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	g := &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Usage: store, Info: declaresCodexModels("pluxy/codex")}
	g.Endpoint = func(_ context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		if ext != "pluxy/codex" {
			return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true}}}}
		}
		if a.Credential != nil || len(a.Settings) != 0 || a.ID != "c" && a.ID != "managed" {
			t.Errorf("catalog endpoint account = %+v; want the first Codex account ID only", a)
		}
		if req.Model != "" {
			t.Errorf("catalog endpoint model = %q", req.Model)
		}
		evs := bodyReply("application/json", `{"models":[]}`)
		evs[0].Response.Format = "codex.models"
		return &events{evs: evs}
	}
	return g, state, &attempts, creds
}

func catalogSlugs(t *testing.T, body []byte) []string {
	t.Helper()
	var got struct{ Models []struct{ Slug string } }
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("catalog body %s: %v", body, err)
	}
	slugs := []string{}
	for _, m := range got.Models {
		slugs = append(slugs, m.Slug)
	}
	return slugs
}

func TestCatalogWithoutCodexAccounts(t *testing.T) {
	g, _, _, _ := catalogGeneration(t, nil)
	if w := catalogGET(t, g); w.Code != 200 || w.Body.String() != `{"models":[]}` {
		t.Errorf("catalog of an empty pool: status %d body %s", w.Code, w.Body)
	}
	g, _, _, _ = catalogGeneration(t, []route.Account{{ID: "other", Extension: "other"}})
	g.Endpoint = func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("the endpoint ran with no Codex account")
		return &events{evs: bodyReply("application/json", `{"models":[]}`)}
	}
	w := catalogGET(t, g)
	if got := catalogSlugs(t, w.Body.Bytes()); w.Code != 200 || !slices.Equal(got, []string{"gpt-6.1-sol", "gpt-no-entry"}) {
		t.Errorf("catalog of a pool without Codex: status %d slugs %v, want the pool's models", w.Code, got)
	}
}

func TestCatalogWithoutDeclaringExtension(t *testing.T) {
	g, _, _, _ := catalogGeneration(t, []route.Account{{ID: "c", Extension: "pluxy/codex", Models: []route.ModelEntry{{Name: "gpt-6.1-sol"}}}})
	g.Endpoint = func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("the endpoint ran with no extension declaring codex.models")
		return &events{evs: bodyReply("application/json", `{"models":[{"slug":"gpt-6.1-sol"}]}`)}
	}
	for _, info := range []func(string) protocol.Info{declaresCodexModels(), nil} {
		g.Info = info
		w := catalogGET(t, g)
		if got := catalogSlugs(t, w.Body.Bytes()); w.Code != 200 || !slices.Equal(got, []string{"gpt-6.1-sol"}) {
			t.Errorf("catalog with no extension declaring codex.models: status %d slugs %v", w.Code, got)
		}
	}
}

func TestCatalogServedByDeclaringExtension(t *testing.T) {
	accounts := []route.Account{
		{ID: "plain", Extension: "pluxy/codex", Models: []route.ModelEntry{{Name: "gpt-6.1-sol"}}},
		{ID: "d", Extension: "acme/codex-like", Models: []route.ModelEntry{{Name: "gpt-6.1-sol"}}},
	}
	g, _, _, _ := catalogGeneration(t, accounts)
	g.Info = declaresCodexModels("acme/codex-like")
	var served struct{ ext, account string }
	g.Endpoint = func(_ context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		served.ext, served.account = ext, a.ID
		if req.Native == nil || req.Native.Format != "codex.models" {
			t.Errorf("endpoint request = %+v; want a codex.models native request", req.Native)
		}
		evs := bodyReply("application/json", `{"models":[{"slug":"gpt-6.1-sol"}]}`)
		evs[0].Response.Format = "codex.models"
		return &events{evs: evs}
	}
	for _, headers := range [][]string{nil, {"X-Goog-Api-Client", "google-genai-sdk/3.7.0"}} {
		served.ext, served.account = "", ""
		w := catalogGET(t, g, headers...)
		if w.Code != 200 || w.Body.String() != `{"models":[{"slug":"gpt-6.1-sol"}]}` {
			t.Errorf("catalog with headers %v: status %d body %s", headers, w.Code, w.Body)
		}
		if served.ext != "acme/codex-like" || served.account != "d" {
			t.Errorf("catalog with headers %v served by %+v; want extension acme/codex-like and its account d", headers, served)
		}
	}
}

func TestCatalogBypassesRouting(t *testing.T) {
	for _, scenario := range []string{"cooldown", "busy", "older quota", "round robin", "other first", "endpoint failure"} {
		t.Run(scenario, func(t *testing.T) {
			a := route.Account{ID: "c", Extension: "pluxy/codex", Models: []route.ModelEntry{{Name: "gpt-6.1-sol"}}, MaxConcurrency: 1}
			if scenario == "older quota" {
				a.MaxConcurrency = 0
			}
			accounts := []route.Account{a}
			if scenario == "round robin" {
				accounts = append(accounts, route.Account{ID: "d", Extension: "pluxy/codex", Models: a.Models})
			}
			if scenario == "other first" {
				accounts = append([]route.Account{{ID: "other", Extension: "other", Models: a.Models}}, accounts...)
			}
			g, state, attempts, creds := catalogGeneration(t, accounts)
			if scenario == "endpoint failure" {
				g.Endpoint = func(context.Context, string, protocol.Account, llm.Request) route.Stream {
					return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeQuota, Status: 429, Scope: llm.ScopeCredential, RetryAfterMS: 3600000}}}}
				}
			}
			req := route.Request{LLM: llm.Request{Model: "gpt-6.1-sol"}}
			if scenario == "round robin" {
				req.LLM.Model = ""
				req.AnyModel = true
			}
			var older route.Stream
			if scenario == "cooldown" || scenario == "older quota" {
				req.Attempt = func(context.Context, string, protocol.Account, llm.Request) route.Stream {
					return &events{evs: []llm.Event{{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{}}, {Type: llm.EventError, Error: &llm.Error{Code: llm.CodeQuota, Scope: llm.ScopeCredential, RetryAfterMS: 3600000}}}}
				}
				older = g.Router.Generate(t.Context(), req)
				older.Next()
				if scenario == "cooldown" {
					older.Next()
					older.Close()
					older = nil
				}
			} else if scenario == "busy" || scenario == "round robin" {
				older = g.Router.Generate(t.Context(), req)
				older.Next()
				if scenario == "round robin" {
					older.Next()
					older.Close()
					older = nil
				}
			}
			before := state.Runtime(a, time.Now())
			w := catalogGET(t, g)
			wantStatus := 200
			if scenario == "endpoint failure" {
				wantStatus = 429
			}
			if w.Code != wantStatus {
				t.Errorf("catalog during %s: status %d body %s", scenario, w.Code, w.Body)
			}
			if after := state.Runtime(a, time.Now()); !reflect.DeepEqual(before, after) {
				t.Errorf("catalog changed routing state: before=%+v after=%+v", before, after)
			}
			if n := len(g.Usage.Events(usage.Filter{}, 0, 100).Events); n != 0 {
				t.Errorf("catalog recorded %d usage events", n)
			}
			if creds.renewals != 0 {
				t.Errorf("catalog renewed credentials %d times", creds.renewals)
			}
			if older != nil {
				defer older.Close()
				ev := older.Next()
				if scenario == "older quota" && (ev.Type != llm.EventError || len(state.Runtime(a, time.Now()).Cooldowns) == 0) {
					t.Error("catalog success masked older quota failure")
				}
			}
			if scenario == "round robin" {
				s := g.Router.Generate(t.Context(), req)
				s.Next()
				s.Close()
				if !reflect.DeepEqual(*attempts, []string{"c", "d"}) {
					t.Errorf("catalog moved round robin: attempts %v", *attempts)
				}
			}
		})
	}
}

func TestCatalogDoesNotRenewForNames(t *testing.T) {
	g, _, _, creds := catalogGeneration(t, []route.Account{{ID: "managed", Extension: "pluxy/codex", Managed: true}})
	w := catalogGET(t, g)
	if w.Code != 200 || creds.renewals != 0 {
		t.Fatalf("catalog status=%d credential renewals=%d", w.Code, creds.renewals)
	}
}

func TestCatalogSharedNamesAndOptionalDisplay(t *testing.T) {
	g, _, _, _ := catalogGeneration(t, []route.Account{
		{ID: "other", Extension: "other", Models: []route.ModelEntry{{Name: "different", Alias: "shared"}}},
		{ID: "c", Extension: "pluxy/codex", ModelAlias: []route.ModelAlias{{Name: "gpt-6.1-sol", Alias: "shared", Fork: true}}},
	})
	g.Endpoint = func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		var body struct{ Models []map[string]any }
		if err := json.Unmarshal(req.Native.Body, &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Models) != 2 || body.Models[0]["name"] != "gpt-6.1-sol" || body.Models[1]["name"] != "gpt-no-entry" {
			t.Fatalf("catalog names = %v", body.Models)
		}
		if entry, _ := json.Marshal(body.Models[0]["entry"]); string(entry) != `{"slug":"gpt-6.1-sol"}` || body.Models[1]["entry"] != nil {
			t.Fatalf("catalog entries = %s and %v, want the account's entry for the first name only", entry, body.Models[1]["entry"])
		}
		for _, m := range body.Models {
			if _, ok := m["display_name"]; ok {
				t.Error("empty display_name was sent")
			}
			if _, ok := m["non_codex"]; ok {
				t.Errorf("name %v marked non_codex outside a chain", m["name"])
			}
		}
		evs := bodyReply("application/json", `{"models":[]}`)
		evs[0].Response.Format = "codex.models"
		return &events{evs: evs}
	}
	if w := catalogGET(t, g); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
}

func TestCatalogSendsEveryNameAndTheEntriesThereAre(t *testing.T) {
	g, _, _, _ := catalogGeneration(t, []route.Account{{ID: "c", Extension: "pluxy/codex", Models: []route.ModelEntry{{Name: "gpt-6.1-sol"}, {Name: "gpt-no-entry"}}}})
	got := map[string]bool{}
	g.Endpoint = func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		var body struct {
			Models []struct {
				Name  string
				Entry json.RawMessage
			}
		}
		if err := json.Unmarshal(req.Native.Body, &body); err != nil {
			t.Fatal(err)
		}
		for _, m := range body.Models {
			got[m.Name] = len(m.Entry) > 0
		}
		evs := bodyReply("application/json", `{"models":[]}`)
		evs[0].Response.Format = "codex.models"
		return &events{evs: evs}
	}
	if w := catalogGET(t, g); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if !reflect.DeepEqual(got, map[string]bool{"gpt-6.1-sol": true, "gpt-no-entry": false}) {
		t.Errorf("names sent with an entry = %v, want gpt-6.1-sol with its entry and gpt-no-entry without", got)
	}
}
