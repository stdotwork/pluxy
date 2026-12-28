package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	configEmailID = "someone@example.com"
	loginLabelID  = "jane-example.com"
)

func startLeakCore(t *testing.T, srv *oauthtest.Server) string {
	t.Helper()
	return runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": configEmailID, "priority": 1,
				"settings":   map[string]string{"base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("rate_limited")},
			}},
		},
	})
}

type leakReply struct {
	status  int
	message string
	all     string
}

func readLeakReply(t *testing.T, resp *http.Response) leakReply {
	t.Helper()
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var b strings.Builder
	for name, vs := range resp.Header {
		for _, v := range vs {
			b.WriteString(name + ": " + v + "\n")
		}
	}
	b.Write(raw)
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	return leakReply{status: resp.StatusCode, message: e.Error.Message, all: b.String()}
}

func leakChat(t *testing.T, base string) leakReply {
	t.Helper()
	return readLeakReply(t, post(t, context.Background(), base, clientKey, plainBody))
}

func noRealIDs(t *testing.T, what string, r leakReply) {
	t.Helper()
	if r.status < 400 || r.message == "" {
		t.Errorf("%s: status %d, message %q; want an error with a message\n%s", what, r.status, r.message, r.all)
	}
	for _, id := range []string{configEmailID, loginLabelID, "someone", "jane-example"} {
		if strings.Contains(r.all, id) {
			t.Errorf("%s: the reply holds %q:\n%s", what, id, r.all)
		}
	}
	if strings.Contains(r.all, "@") {
		t.Errorf("%s: the reply holds an '@':\n%s", what, r.all)
	}
}

func TestModelListsDoNotNameAccountsByRealID(t *testing.T) {
	t.Parallel()
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":       configEmailID,
				"models":   []string{"config-model"},
				"settings": map[string]any{"base_url": "http://127.0.0.1:1/v1"},
				"credential": map[string]any{
					"kind": "api_key", "api_key": "sk-model-list-test",
				},
			}},
		},
	})
	for _, path := range []string{"/v1/models", "/v1/models/config-model"} {
		t.Run(path, func(t *testing.T) {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, base+path, nil)
			req.Header.Set("Authorization", "Bearer "+clientKey)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			var all strings.Builder
			for name, values := range resp.Header {
				for _, value := range values {
					all.WriteString(name + ": " + value + "\n")
				}
			}
			all.Write(raw)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("status %d, want 200:\n%s", resp.StatusCode, all.String())
			}
			for _, value := range []string{configEmailID, "@"} {
				if strings.Contains(all.String(), value) {
					t.Errorf("the reply holds %q:\n%s", value, all.String())
				}
			}
		})
	}
}

func expiring(n int) time.Duration {
	if n == 1 {
		return time.Second
	}
	return time.Hour
}

func TestClientErrorsOfRenewalDoNotNameTheAccount(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"unavailable", "invalid_grant"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			srv := oauthtest.New(t)
			srv.AccessTTL = expiring
			base := startLeakCore(t, srv)
			deviceLogin(t, base, srv, loginLabelID)
			time.Sleep(1200 * time.Millisecond)
			srv.RefreshFailure = failure
			for i := range 3 {
				r := leakChat(t, base)
				noRealIDs(t, failure+" request "+string(rune('1'+i)), r)
			}
		})
	}
}

func TestClientErrorsOfRemovedAndDisabledDoNotNameTheAccount(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		want []string
		act  func(t *testing.T, base string)
	}{
		{"removed", []string{"was removed", "not in the credential store"}, func(t *testing.T, base string) {
			if code := manage(t, base, "DELETE", "/accounts/"+loginLabelID, nil, nil); code != http.StatusNoContent {
				t.Fatalf("removing: status %d", code)
			}
		}},
		{"disabled", []string{"is disabled"}, func(t *testing.T, base string) {
			if code := manage(t, base, "PATCH", "/accounts/"+loginLabelID, map[string]any{"disabled": true}, nil); code != http.StatusOK {
				t.Fatalf("disabling: status %d", code)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			srv := oauthtest.New(t)
			const firstTTL = 2 * time.Second
			srv.AccessTTL = func(n int) time.Duration {
				if n == 1 {
					return firstTTL
				}
				return time.Hour
			}
			base := startLeakCore(t, srv)
			deviceLogin(t, base, srv, loginLabelID)
			release := srv.BlockRefresh()
			defer release()
			if code := manage(t, base, "POST", "/models/refresh", nil, nil); code != http.StatusOK {
				t.Fatalf("reading the model lists: status %d", code)
			}
			select {
			case <-srv.RefreshStarted():
			case <-time.After(10 * time.Second):
				t.Fatal("reading the model lists started no renewal of the short-lived token")
			}
			time.Sleep(firstTTL)

			done := make(chan leakReply, 1)
			go func() { done <- leakChat(t, base) }()
			waitUntil(t, "the request reaching the first account", 10*time.Second, func() bool { return len(srv.ChatTokens()) > 0 })
			select {
			case r := <-done:
				t.Fatalf("the request ended before the renewal it should wait for: status %d, message %q", r.status, r.message)
			default:
			}
			c.act(t, base)
			release()
			r := <-done
			noRealIDs(t, c.name, r)
			if !slices.ContainsFunc(c.want, func(w string) bool { return strings.Contains(r.message, w) }) {
				t.Errorf("%s: message %q says none of %q", c.name, r.message, c.want)
			}
		})
	}
}

func retryHeaders(t *testing.T, base string) (status int, message, shouldRetry, retryAfter string) {
	t.Helper()
	resp := post(t, context.Background(), base, clientKey, plainBody)
	r := readLeakReply(t, resp)
	return r.status, r.message, resp.Header.Get("X-Should-Retry"), resp.Header.Get("Retry-After")
}

func TestLongWaitTellsClientsToStop(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, retryAfter string
		stop             bool
	}{{"soonest in 6831s", "6831", true}, {"soonest in 30s", "30", false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", c.retryAfter)
				w.WriteHeader(http.StatusTooManyRequests)
				io.WriteString(w, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`)
			}
			base := startExplainCore(t, u, nil, explainAccount{id: "acct-a", key: "sk-a"})
			for i, want := range []string{"Rate limit reached", "is cooling down; try again in "} {
				status, message, retry, after := retryHeaders(t, base)
				if status != http.StatusTooManyRequests || !strings.Contains(message, want) {
					t.Errorf("request %d: status %d, message %q; want 429 and %q", i+1, status, message, want)
				}
				switch {
				case c.stop && (retry != "false" || after != ""):
					t.Errorf("request %d: X-Should-Retry %q, Retry-After %q; want false and none", i+1, retry, after)
				case !c.stop && (retry != "" || after == ""):
					t.Errorf("request %d: X-Should-Retry %q, Retry-After %q; want none and a wait", i+1, retry, after)
				}
			}
			if n := len(usedKeys(u)); n != 1 {
				t.Errorf("the upstream got %d requests, want 1: the second request finds the account cooling", n)
			}
		})
	}
}

func TestAnOutageIsNotReportedAsARateLimit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, path, body, kind string
	}{
		{"chat", "/v1/chat/completions", plainBody, "server_error"},
		{"responses", "/v1/responses", `{"model":"gpt-test","input":"hi"}`, "server_error"},
		{"messages", "/v1/messages", `{"model":"gpt-test","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`, "api_error"},
	} {
		for _, reachable := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, upstream reachable %t", c.name, reachable), func(t *testing.T) {
				t.Parallel()
				u := newUpstream(t)
				u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Retry-After", "20")
					w.WriteHeader(http.StatusServiceUnavailable)
					io.WriteString(w, `{"error":{"message":"upstream overloaded","type":"server_error"}}`)
				}
				cause := "upstream overloaded"
				if !reachable {
					u.URL, cause = "http://127.0.0.1:1", "upstream unreachable"
				}
				base := startExplainCore(t, u, nil, explainAccount{id: "acct-a", key: "sk-a"})
				postPath(t, context.Background(), base, c.path, clientKey, c.body).Body.Close()
				resp := postPath(t, context.Background(), base, c.path, clientKey, c.body)
				r := readLeakReply(t, resp)
				if r.status != http.StatusServiceUnavailable || (resp.Header.Get("Retry-After") != "") != reachable || resp.Header.Get("X-Should-Retry") != "" {
					t.Errorf("status %d, Retry-After %q, X-Should-Retry %q; want 503, and a wait only when the rest is long", r.status, resp.Header.Get("Retry-After"), resp.Header.Get("X-Should-Retry"))
				}
				if strings.Contains(r.message, "try again in") != reachable || !strings.Contains(r.message, cause) || !strings.Contains(r.all, `"`+c.kind+`"`) {
					t.Errorf("body %s; want type %s and %q, and the wait only when the rest is long", r.all, c.kind, cause)
				}
			})
		}
	}
}

func TestALongOutageTellsClientsToStopOnEveryTransport(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":{"message":"maintenance","type":"server_error"}}`)
	}
	base := startExplainCore(t, u, nil, explainAccount{id: "acct-a", key: "sk-a"})
	retryHeaders(t, base)
	const want = "maintenance"
	status, message, retry, after := retryHeaders(t, base)
	if status != http.StatusServiceUnavailable || !strings.Contains(message, want) || retry != "false" || after != "" {
		t.Errorf("HTTP: status %d, message %q, X-Should-Retry %q, Retry-After %q; want 503, %q, false and none", status, message, retry, after, want)
	}
	m := wsTurn(t, dialResponses(t, base), wsCreate("hi", ""))
	headers, _ := m["headers"].(map[string]any)
	e, _ := m["error"].(map[string]any)
	if m["type"] != "error" || m["status"] != float64(status) || headers["X-Should-Retry"] != retry || headers["Retry-After"] != nil || e["message"] != message {
		t.Errorf("WebSocket: %v; want an error with the status, X-Should-Retry and message of the HTTP reply", m)
	}
	if n := len(usedKeys(u)); n != 1 {
		t.Errorf("the upstream got %d requests, want 1", n)
	}
}

func TestEveryAccountNeedingSignInTellsClientsToStop(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "credentials")
	store, err := cred.Open(cred.FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(cred.Record{ID: "login-a", Extension: "pluxy/openai-compatible", State: cred.StateReauth,
		Account: route.Account{Models: []route.ModelEntry{{Name: "gpt-test"}}}, Reason: "the provider refused the sign-in",
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-login"}}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": dir,
		"extension":       map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json")},
	})
	status, message, retry, after := retryHeaders(t, base)
	if want := `no account can serve model "gpt-test": every account that serves it needs a new sign-in`; status != http.StatusNotFound || message != want {
		t.Errorf("status %d, message %q; want 404 and %q", status, message, want)
	}
	if retry != "false" || after != "" {
		t.Errorf("X-Should-Retry %q, Retry-After %q; want false and none", retry, after)
	}
}
