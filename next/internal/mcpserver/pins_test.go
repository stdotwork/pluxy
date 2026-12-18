package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

type pinCore struct {
	mu    sync.Mutex
	calls []string
}

func (p *pinCore) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		p.calls = append(p.calls, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery+" "+strings.TrimSpace(string(body)))
		p.mu.Unlock()
		session := strings.TrimPrefix(r.URL.Path, "/v0/management/session-pins/")
		switch {
		case r.Method == http.MethodPut:
			var req management.SessionPinRequest
			json.Unmarshal(body, &req)
			w.Write([]byte(`{"session":"` + session + `","id":"` + req.Account + `","name":"Work","account":"acc_9","expires":"2027-01-15T07:00:00Z"}`))
		case r.Method == http.MethodDelete && session == "free":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"session \"free\" is not pinned"}}`))
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/v0/management/route":
			w.Write([]byte(`{"model":"m","order":[{"id":"work","account":"acc_9","provider":"p","model":"m","pick":"pinned"}],"left_out":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (p *pinCore) took() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.calls
	p.calls = nil
	return out
}

func callWithMeta(id int, tool, args, meta string) string {
	return `{"jsonrpc":"2.0","id":` + strconv.Itoa(id) + `,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `,"_meta":` + meta + `}}`
}

func initializeAs(client string) string {
	return `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"` + client + `","version":"1"}}}`
}

func TestPinSessionTakesTheCallersSession(t *testing.T) {
	env := map[string]string{"CLAUDE_CODE_SESSION_ID": "claude-1"}
	for _, c := range []struct {
		name     string
		lines    []string
		wantCall string
		wantFrom string
		wantNote bool
	}{
		{name: "codex", lines: []string{initializeAs("codex-mcp-client"), callWithMeta(1, "pin_session", `{"account":"work"}`, `{"sessionId":"thread-1","threadId":"thread-1","progressToken":1}`)},
			wantCall: `PUT /v0/management/session-pins/thread-1? {"account":"work"}`, wantFrom: "codex"},
		{name: "opencode", lines: []string{initializeAs("opencode"), callWithMeta(1, "pin_session", `{"account":"work"}`, `{"ai.opencode/sessionID":"ses_1"}`)},
			wantCall: `PUT /v0/management/session-pins/ses_1? {"account":"work"}`, wantFrom: "opencode"},
		{name: "claude code", lines: []string{initializeAs("claude-code"), callWithMeta(1, "pin_session", `{"account":"work"}`, `{"claudecode/toolUseId":"toolu_1"}`)},
			wantCall: `PUT /v0/management/session-pins/claude-1? {"account":"work"}`, wantFrom: "claude-code", wantNote: true},
		{name: "argument first", lines: []string{initializeAs("codex-mcp-client"), callWithMeta(1, "pin_session", `{"account":"work","session":"a/b"}`, `{"sessionId":"thread-1"}`)},
			wantCall: `PUT /v0/management/session-pins/a%2Fb? {"account":"work"}`, wantFrom: "argument"},
	} {
		t.Run(c.name, func(t *testing.T) {
			core := &pinCore{}
			s := serverFor(core.serve(t), "k")
			s.Getenv = func(k string) string { return env[k] }
			got := exchangeWith(t, s, c.lines...)
			res := resultOf(t, got[1])
			if res.IsError {
				t.Fatalf("pin_session failed: %s", res.Content[0].Text)
			}
			var out map[string]any
			json.Unmarshal([]byte(res.Content[0].Text), &out)
			if calls := core.took(); len(calls) != 1 || calls[0] != c.wantCall {
				t.Errorf("core got %q, want %q", calls, c.wantCall)
			}
			if out["session_from"] != c.wantFrom || out["account"] != "work" || out["public_id"] != "acc_9" || !strings.Contains(out["unpin"].(string), "unpin_session") {
				t.Errorf("reply %v", out)
			}
			if _, has := out["note"]; has != c.wantNote {
				t.Errorf("note in %v: %v, want %v", out, has, c.wantNote)
			}
		})
	}
}

func TestPinSessionNeedsASessionWhenTheToolGivesNone(t *testing.T) {
	core := &pinCore{}
	s := serverFor(core.serve(t), "k")
	s.Getenv = func(k string) string { return map[string]string{"CLAUDE_CODE_SESSION_ID": "inherited"}[k] }
	got := exchangeWith(t, s, initializeAs("pi"), callWithMeta(1, "pin_session", `{"account":"work"}`, `{}`), callWithMeta(2, "unpin_session", `{}`, `{}`))
	for _, r := range got[1:] {
		res := resultOf(t, r)
		if !res.IsError || !strings.Contains(res.Content[0].Text, "session is required") || !strings.Contains(res.Content[0].Text, "$CLAUDE_CODE_SESSION_ID") {
			t.Errorf("without a session: %+v", res)
		}
	}
	if calls := core.took(); len(calls) != 0 {
		t.Errorf("core got %q, want nothing", calls)
	}
}

func TestUnpinSessionSaysWhetherItWasPinned(t *testing.T) {
	core := &pinCore{}
	got := exchangeWith(t, serverFor(core.serve(t), "k"),
		callWithMeta(1, "unpin_session", `{}`, `{"sessionId":"thread-1"}`),
		callWithMeta(2, "unpin_session", `{"session":"free"}`, `{}`))
	for i, want := range []string{`"was_pinned":true`, `"was_pinned":false`} {
		if res := resultOf(t, got[i]); res.IsError || !strings.Contains(res.Content[0].Text, want) {
			t.Errorf("unpin %d: %+v, want %s", i, res, want)
		}
	}
	if calls := core.took(); len(calls) != 2 || !strings.HasPrefix(calls[0], "DELETE /v0/management/session-pins/thread-1?") || !strings.HasPrefix(calls[1], "DELETE /v0/management/session-pins/free?") {
		t.Errorf("core got %q", calls)
	}
}

func TestRouteAsksForTheCallersSession(t *testing.T) {
	core := &pinCore{}
	got := exchangeWith(t, serverFor(core.serve(t), "k"),
		callWithMeta(1, "route", `{"model":"m"}`, `{"sessionId":"thread-1"}`),
		callWithMeta(2, "route", `{"model":"m"}`, `{}`))
	for _, r := range got {
		if res := resultOf(t, r); res.IsError {
			t.Fatalf("route: %+v", res)
		}
	}
	calls := core.took()
	if len(calls) != 2 || !strings.Contains(calls[0], "session=thread-1") || strings.Contains(calls[1], "session=") {
		t.Errorf("core got %q, want the session only when the tool gave one", calls)
	}
}
