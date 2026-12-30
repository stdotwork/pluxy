package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestBorrowedAttemptsStayOnTheOriginalLink(t *testing.T) {
	for _, tc := range []struct {
		name, home, link           string
		generation                 uint64
		status, reserved, released int
	}{
		{"reconnect", "home-a", "first", 1, 200, 2, 1},
		{"switch", "home-b", "second", 3, 503, 1, 1},
		{"relink", "home-a", "second", 3, 503, 1, 1},
		{"switch while reserving", "home-b", "second", 3, 503, 2, 2},
		{"already streaming", "home-b", "second", 3, 200, 1, 0},
		{"refused after renewal", "home-a", "first", 1, 200, 2, 1},
		{"refused after switch", "home-b", "second", 3, 503, 1, 1},
		{"server error after switch", "home-b", "second", 3, 500, 1, 1},
		{"stream error after switch", "home-b", "second", 3, 200, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, store := meterFor(t)
				c := &requestsCore{q: NewRequests(), usage: store}
				s, err := cred.Open(cred.FileBackend{Dir: t.TempDir()})
				if err != nil {
					t.Fatal(err)
				}
				m := cred.NewManager(s, signInProvider{}, cred.Options{LinkChanged: RequestLinkChanged(c)})
				t.Cleanup(m.Close)
				var calls []string
				hold := newHold()
				send := func(ctx context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
					calls = append(calls, a.Credential.AccessToken)
					if len(calls) > 1 {
						return &events{evs: hello(req)}
					}
					switch tc.name {
					case "refused after renewal", "refused after switch":
						refusal := &llm.Error{Code: llm.CodeAuth, Status: 401, Scope: llm.ScopeCredential, Retryable: true}
						return &held{ctx: ctx, h: hold, post: []llm.Event{{Type: llm.EventError, Error: refusal}}}
					case "server error after switch", "stream error after switch":
						failure := &llm.Error{Code: llm.CodeUpstream, Status: 500, Scope: llm.ScopeEndpoint, Message: "upstream returned 500 Internal Server Error"}
						reply := &held{ctx: ctx, h: hold, post: []llm.Event{{Type: llm.EventError, Error: failure}}}
						if req.Stream {
							reply.pre = replyStart
						}
						return reply
					}
					if req.Stream {
						return &held{ctx: ctx, h: hold, pre: replyStart, post: replyEnd}
					}
					limit := &llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: 1000}
					return &singleEventStream{ev: llm.Event{Type: llm.EventError, Error: limit}}
				}
				pauseAfter := 1
				router, err := route.New(route.Config{MaxWaitMS: 3000, PauseProviderAfter: &pauseAfter}, nil, send, nil)
				if err != nil {
					t.Fatal(err)
				}
				router.UseCredentials(m)
				router.LinkChanged = RequestLinkChanged(c)
				reserved, released := 0, 0
				router.ReserveSpend = func(context.Context, *route.Account, []string, llm.Request) (string, func(), string) {
					reserved++
					if tc.name == "switch while reserving" && reserved == 2 {
						hold.entered <- struct{}{}
						<-hold.release
					}
					return "hold", func() { released++ }, ""
				}
				m.OnChange(func() {
					accounts := m.Accounts()
					for i := range accounts {
						accounts[i].Lent = true
						rec, _ := m.Record(accounts[i].ID)
						if waiting, _ := m.WaitingForHome(rec, time.Now()); waiting {
							accounts[i].Held = route.HealthWaitingForHome
						}
					}
					if err := router.SetAccounts(accounts, nil); err != nil {
						t.Fatal(err)
					}
				})
				lease := func(home, link, tag string, generation uint64) {
					t.Helper()
					c.link.Store(generation)
					if err := m.SetLeaseLink(home, link); err != nil {
						t.Fatal(err)
					}
					rec := cred.Record{ID: "work", Extension: "test/sign-in", Credential: protocol.Credential{
						Kind: protocol.CredentialOAuth, AccessToken: tag, ExpiresAt: time.Now().Add(time.Hour).Unix(),
					}}
					if errs := m.SetLeased(home, []cred.Record{rec}, nil); len(errs) > 0 {
						t.Fatal(errs)
					}
				}
				lease("home-a", "first", "initial", 1)
				c.g = &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: send, Requests: c.q, Usage: c.usage}
				h := NewHandler(c, nil)
				ask := func(body string) *httptest.ResponseRecorder {
					req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
					req.Header.Set("Authorization", "Bearer k")
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					return w
				}
				done := make(chan *httptest.ResponseRecorder, 1)
				body := heldChatBody
				if tc.name == "already streaming" || tc.name == "stream error after switch" {
					body = heldChatStreamBody
				}
				go func() { done <- ask(body) }()
				switch tc.name {
				case "reconnect", "switch", "relink":
					synctest.Wait()
				default:
					select {
					case <-hold.entered:
					case <-done:
						t.Fatal("request ended early")
					}
				}
				if !slices.Equal(calls, []string{"initial"}) || c.q.Len() != 1 {
					t.Fatalf("before changing link, calls=%v active=%d", calls, c.q.Len())
				}
				lease(tc.home, tc.link, "updated", tc.generation)
				close(hold.release)
				response := <-done
				status := response.Code
				if tc.name == "already streaming" && (!strings.Contains(response.Body.String(), " last") || !strings.Contains(response.Body.String(), "[DONE]")) {
					t.Errorf("stream cut short: %s", response.Body)
				}
				e := onlyEvent(t, c.usage)
				want := []string{"initial"}
				if tc.generation == 1 {
					want = append(want, "updated")
				}
				wantFailed := tc.status != 200 || tc.name == "stream error after switch"
				if status != tc.status || e.LinkGeneration != 1 || e.Failed != wantFailed || !slices.Equal(calls, want) {
					t.Errorf("status %d, usage origin %d, failed %v, sign-ins %v, want status %d on link 1 with %v", status, e.LinkGeneration, e.Failed, calls, tc.status, want)
				}
				if reserved != tc.reserved || released != tc.released {
					t.Errorf("reserved %d released %d, want %d and %d", reserved, released, tc.reserved, tc.released)
				}
				callsBefore := len(calls)
				if fresh := ask(heldChatBody); fresh.Code != 200 || !slices.Equal(calls[callsBefore:], []string{"updated"}) || c.lastEvent(t).LinkGeneration != tc.generation {
					t.Errorf("fresh request got %d %s, want the current link to serve it", fresh.Code, fresh.Body)
				}
			})
		})
	}
}
