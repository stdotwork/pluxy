package e2e

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
)

func TestCodexSubscriptionLoginAndConcurrentRefresh(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	srv.AccessTTL = func(n int) time.Duration {
		if n == 1 {
			return 0
		}
		return time.Hour
	}
	release := srv.BlockRefresh()
	defer release()
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	settings := map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL}
	var l loginReply
	if code := manage(t, base, "POST", "/accounts", map[string]any{"id": "chatgpt", "method": "device", "settings": settings}, &l); code != http.StatusAccepted ||
		l.Login.Prompt == nil || l.Login.Prompt.UserCode == "" {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	deadline := time.Now().Add(15 * time.Second)
	for l.Login.State == "pending" {
		if time.Now().After(deadline) {
			t.Fatal("the login did not finish")
		}
		time.Sleep(100 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}

	front := frontCore(t, base)
	const n = 10
	var wg sync.WaitGroup
	status := make([]int, n)
	text := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := postPath(t, context.Background(), front.URL, "/v1/responses", clientKey, `{"model":"gpt-6.1-sol","input":"Say hello"}`)
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			status[i], text[i] = resp.StatusCode, string(b)
		}()
	}
	select {
	case <-srv.RefreshStarted():
	case <-time.After(10 * time.Second):
		t.Fatal("no refresh reached the login server")
	}
	front.waitFor(t, n)
	release()
	wg.Wait()
	for i := range n {
		if status[i] != http.StatusOK || !strings.Contains(text[i], "Hello from the conformance kit.") {
			t.Errorf("request %d: status %d, body %s", i, status[i], text[i])
		}
	}
	if c := srv.RefreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
	reqs := srv.Requests()
	if len(reqs) != n {
		t.Fatalf("%d model requests reached the upstream, want %d", len(reqs), n)
	}
	for _, r := range reqs {
		if r.Path != "/backend-api/codex/responses" {
			t.Errorf("request went to %s", r.Path)
		}
		if got := r.Header.Get("Chatgpt-Account-Id"); got != codextest.AccountID {
			t.Errorf("Chatgpt-Account-Id = %q, want %q", got, codextest.AccountID)
		}
		if r.Header.Get("Authorization") != reqs[0].Header.Get("Authorization") {
			t.Fatalf("requests used different tokens")
		}
		if stream, _ := r.Body["stream"].(bool); !stream {
			t.Errorf("a request was not streamed upstream: %v", r.Body)
		}
	}
}

func TestCodexClientHeadersAndRemoteCompactionThroughCore(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "chatgpt", "models": []string{"gpt-6.1-sol"},
				"settings": map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text"),
					"data": map[string]any{"id_token": codextest.IDToken(), "account_id": codextest.AccountID}},
			}},
		},
	})
	sent := []string{
		"x-openai-subagent", "review",
		"x-codex-parent-thread-id", "0199a2b3-parent-thread",
		"x-codex-exclude", "tools",
		"x-codex-exclude-stream-fields", "delta.sequence_number,reasoning.added.encrypted_content",
	}
	turns := func() []codextest.Request { return codexTurns(srv) }
	arrived := func(when string) {
		t.Helper()
		reqs := turns()
		if len(reqs) == 0 {
			t.Fatalf("%s: no request reached the upstream", when)
		}
		h := reqs[len(reqs)-1].Header
		if h.Get("Chatgpt-Account-Id") != codextest.AccountID {
			t.Errorf("%s: not sent as the subscription account", when)
		}
		for i := 0; i < len(sent); i += 2 {
			if got := h.Get(sent[i]); got != sent[i+1] {
				t.Errorf("%s: %s = %q, want %q", when, sent[i], got, sent[i+1])
			}
		}
	}
	item := `"type":"compaction"`
	for _, stream := range []bool{true, false} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, base+"/v1/responses",
			strings.NewReader(`{"model":"gpt-6.1-sol","stream":`+strconv.FormatBool(stream)+`,"input":[{"type":"message","role":"user","content":"hi"},{"type":"compaction_trigger"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+clientKey)
		for i := 0; i < len(sent); i += 2 {
			req.Header.Set(sent[i], sent[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), codextest.CompactionContent) ||
			!strings.Contains(string(body), codextest.CompactionID) || !strings.Contains(string(body), item) {
			t.Errorf("stream %v: status %d, body %s; want the compaction item", stream, resp.StatusCode, body)
		}
		arrived("HTTP")
		input, _ := turns()[len(turns())-1].Body["input"].([]any)
		if len(input) != 2 || !reflect.DeepEqual(input[1], map[string]any{"type": "compaction_trigger"}) {
			t.Errorf("stream %v: input upstream = %v, want the trigger last and unchanged", stream, input)
		}
	}

	before := len(turns())
	c := dialResponses(t, base, sent...)
	wsTurn(t, c, map[string]any{"type": "response.create", "model": "gpt-6.1-sol", "input": []any{}})
	if len(turns()) != before+1 {
		t.Fatalf("%d upstream requests after the socket turn, want %d", len(turns()), before+1)
	}
	arrived("WebSocket client")
}

func codexTurns(srv *codextest.Server) []codextest.Request {
	var out []codextest.Request
	for _, r := range srv.Requests() {
		if strings.HasSuffix(r.Path, "/responses") {
			out = append(out, r)
		}
	}
	return out
}
