package main

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk/conformance"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type codexProcess struct {
	*host.Extension
	mu    sync.Mutex
	quota *llm.Quota
}

func startCodexProcess(t *testing.T, manifest string, opts host.Options) *codexProcess {
	t.Helper()
	x := &codexProcess{}
	opts.Log = io.Discard
	opts.ReplyQuota = func(_, _ string, q *protocol.Quota, _ time.Time) {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.quota = q
	}
	ext, err := host.Start(manifest, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	x.Extension = ext
	return x
}

func (x *codexProcess) turn(t *testing.T, ctx context.Context, acct protocol.Account, c *claudeConversation) ([]llm.Event, *llm.Quota) {
	t.Helper()
	s := x.Generate(ctx, acct, c.request(t))
	defer s.Close()
	var events []llm.Event
	for {
		ev := s.Next()
		ev.AccountQuota, ev.AccountQuotaAt = nil, 0
		events = append(events, ev)
		if ev.Terminal() {
			x.mu.Lock()
			defer x.mu.Unlock()
			q := x.quota
			x.quota = nil
			return events, q
		}
	}
}

func TestContinuedTurnsEndAsOverHTTP(t *testing.T) {
	const (
		usageLimit = `{"type":"usage_limit_reached","message":"The usage limit has been reached","resets_in_seconds":600}`
		tooLong    = `{"type":"invalid_request_error","code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}`
	)
	wrapped := func(status, body, headers string) string {
		return `{"type":"error","status":` + status + `,"error":` + body + `,"headers":` + headers + `}`
	}
	refusedOverHTTP := func(status int, body string, h http.Header) *upstreamReply {
		return &upstreamReply{status: status, body: `{"error":` + body + `}`, header: h}
	}
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	x := startCodexProcess(t, manifest, host.Options{})
	for _, tc := range []struct {
		name     string
		socket   []string
		http     *upstreamReply
		last     string
		code     string
		attempts string
		quota    bool
	}{
		{name: "answered", socket: append([]string{rateLimitsFrame}, turnFrames(2)...), last: llm.EventFinish, attempts: "whole new", quota: true},
		{name: "quota after the start", socket: append([]string{createdFrame, rateLimitsFrame}, turnFrames(2)[1:]...), last: llm.EventFinish, attempts: "whole new", quota: true},
		{name: "overloaded", socket: []string{createdFrame, overloadedFrame}, last: llm.EventError, code: llm.CodeUnavailable, attempts: "whole new"},
		{name: "incomplete and empty", socket: []string{createdFrame, incompleteZero}, last: llm.EventError, code: llm.CodeUpstream, attempts: "whole new"},
		{name: "usage limit", socket: []string{wrapped("429", usageLimit, `{"x-codex-primary-used-percent":100,"x-codex-primary-window-minutes":"300","x-codex-primary-reset-after-seconds":600}`)},
			http: refusedOverHTTP(429, usageLimit, http.Header{"X-Codex-Primary-Used-Percent": {"100"}, "X-Codex-Primary-Window-Minutes": {"300"}, "X-Codex-Primary-Reset-After-Seconds": {"600"}}),
			last: llm.EventError, code: llm.CodeQuota, attempts: "whole new", quota: true},
		{name: "signed out", socket: []string{wrapped("401", `{"code":"token_expired","message":"token expired"}`, `{}`)},
			http: refusedOverHTTP(401, `{"code":"token_expired","message":"token expired"}`, nil), last: llm.EventError, code: llm.CodeAuth, attempts: "whole new"},
		{name: "too long", socket: []string{wrapped("400", tooLong, `{}`)}, http: refusedOverHTTP(400, tooLong, nil),
			last: llm.EventError, code: llm.CodeInvalidRequest, attempts: "whole new whole"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(on bool) (*statefulUpstream, []llm.Event, *llm.Quota) {
				u := newStatefulUpstream(t)
				u.script = func(n int) *upstreamReply {
					switch {
					case n == 1:
						return nil
					case !on && tc.http != nil:
						return tc.http
					}
					return &upstreamReply{frames: tc.socket}
				}
				c := newClaudeConversation()
				if events, _ := x.turn(t, context.Background(), newInputAccount(u, on), c); events[len(events)-1].Type != llm.EventFinish {
					t.Fatalf("the first turn ended with %+v", events[len(events)-1].Error)
				}
				c.answered(1, "a")
				events, quota := x.turn(t, context.Background(), newInputAccount(u, on), c)
				return u, events, quota
			}
			u, got, gotQuota := run(true)
			_, want, wantQuota := run(false)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("events\n%s\nover HTTP\n%s", raw(got), raw(want))
			}
			if !reflect.DeepEqual(gotQuota, wantQuota) || (gotQuota != nil) != tc.quota {
				t.Errorf("quota %+v, over HTTP %+v; want one: %v", gotQuota, wantQuota, tc.quota)
			}
			last := got[len(got)-1]
			if last.Type != tc.last || last.Error != nil && last.Error.Code != tc.code {
				t.Errorf("ended with %s %+v, want %s %s", last.Type, last.Error, tc.last, tc.code)
			}
			if kinds := u.kinds(); kinds != tc.attempts {
				t.Errorf("sent %s, want %s", kinds, tc.attempts)
			}
		})
	}

	t.Run("foreign reasoning is left out", func(t *testing.T) {
		u := newStatefulUpstream(t)
		u.script = func(n int) *upstreamReply {
			if n == 2 || n == 3 {
				return &upstreamReply{frames: []string{wrapped("400", `{"type":"invalid_request_error","code":"invalid_encrypted_content","message":"The encrypted content could not be verified."}`, `{}`)}}
			}
			return nil
		}
		c := newClaudeConversation()
		x.turn(t, context.Background(), newInputAccount(u, true), c)
		c.answered(1, "a")
		events, _ := x.turn(t, context.Background(), newInputAccount(u, true), c)
		if last := events[len(events)-1]; last.Type != llm.EventFinish {
			t.Fatalf("ended with %+v", last.Error)
		}
		if got := u.kinds(); got != "whole new whole whole" {
			t.Fatalf("sent %s", got)
		}
		for _, item := range u.sent()[3].conversation {
			if strings.Contains(string(item), "encrypted_content") {
				t.Errorf("the last request still has %s", item)
			}
		}
	})

	t.Run("silent upstream", func(t *testing.T) {
		limit := int64(150)
		quick := startCodexProcess(t, manifest, host.Options{Timeouts: func() *protocol.Timeouts { return &protocol.Timeouts{HeaderMS: &limit, IdleMS: &limit} }})
		for name, frames := range map[string][]string{"before the first frame": nil, "after the start": {createdFrame, itemAddedFrame, textDeltaFrame}} {
			run := func(on bool) *llm.Error {
				u := newStatefulUpstream(t)
				u.script = func(n int) *upstreamReply {
					if n == 1 {
						return nil
					}
					return &upstreamReply{frames: frames, then: func(ctx context.Context, _ *websocket.Conn) { <-ctx.Done() }}
				}
				c := newClaudeConversation()
				quick.turn(t, context.Background(), newInputAccount(u, on), c)
				c.answered(1, "a")
				events, _ := quick.turn(t, context.Background(), newInputAccount(u, on), c)
				return events[len(events)-1].Error
			}
			got, want := run(true), run(false)
			if got == nil || want == nil {
				t.Fatalf("%s: the turn did not time out: %+v, over HTTP %+v", name, got, want)
			}
			if frames == nil && (got.Code != llm.CodeExtensionTimeout || !got.Retryable) {
				t.Errorf("%s: %+v; want the retry-safe timeout", name, got)
			}
			if got.Code != want.Code || got.Scope != want.Scope || got.Status != want.Status || got.Retryable != want.Retryable {
				t.Errorf("%s: %+v, over HTTP %+v", name, got, want)
			}
		}
	})

	t.Run("payload rules apply once to the whole message", func(t *testing.T) {
		rules := &payload.Rules{Filter: []payload.FilterRule{{Models: []payload.Model{{Name: "gpt-test"}}, Params: []string{"input.0"}}},
			Override: []payload.Rule{{Models: []payload.Model{{Name: "gpt-test"}}, Params: map[string]any{"service_tier": "priority"}}}}
		ruled := startCodexProcess(t, manifest, host.Options{Payload: func() *payload.Rules { return rules }})
		on, off := newStatefulUpstream(t), newStatefulUpstream(t)
		c := newClaudeConversation()
		for n := 1; n <= 3; n++ {
			ruled.turn(t, context.Background(), newInputAccount(on, true), c)
			ruled.turn(t, context.Background(), newInputAccount(off, false), c)
			c.answered(n, "a")
		}
		if got := on.kinds(); got != "whole new new" {
			t.Fatalf("sent %s", got)
		}
		overHTTP := off.sent()
		for i, s := range on.sent() {
			sameConversation(t, "a ruled turn", s, overHTTP[i])
			if string(s.fields["service_tier"]) != `"priority"` || len(overHTTP[i].conversation) != 1+4*i {
				t.Errorf("turn %d: service tier %s, %d items", i+1, s.fields["service_tier"], len(overHTTP[i].conversation))
			}
		}
	})

	t.Run("request capture", func(t *testing.T) {
		u := newStatefulUpstream(t)
		c := newClaudeConversation()
		var seen []protocol.Diagnostic
		ctx := host.WithCapture(context.Background(), func(_ string, d protocol.Diagnostic) { seen = append(seen, d) })
		x.turn(t, ctx, newInputAccount(u, true), c)
		c.answered(1, "the tool said so")
		x.turn(t, ctx, newInputAccount(u, true), c)
		if len(seen) != 2 || len(seen[0].Upstream) != 2 || len(seen[1].Upstream) != 1 {
			t.Fatalf("captured %+v, want the handshake and the message, then a message", seen)
		}
		if h := seen[0].Upstream[0]; h.Response == nil || h.Response.Status != http.StatusSwitchingProtocols {
			t.Errorf("the first exchange is %+v, want the handshake", h)
		}
		for i, d := range []protocol.UpstreamExchange{seen[0].Upstream[1], seen[1].Upstream[0]} {
			if d.Request.Body != string(raw(u.sent()[i].fields)) || d.Request.URL != strings.Replace(u.URL, "http", "ws", 1)+"/responses" {
				t.Errorf("turn %d: captured %s %s, the upstream got %s", i+1, d.Request.URL, d.Request.Body, raw(u.sent()[i].fields))
			}
			if d.Response == nil || d.Response.Status != http.StatusOK || !strings.Contains(d.Response.Body, "response.completed") {
				t.Errorf("turn %d: captured the reply %+v", i+1, d.Response)
			}
		}
	})

	t.Run("an account with a proxy", func(t *testing.T) {
		u := newStatefulUpstream(t)
		proxy := newFrozenProxy(t, u.Listener.Addr().String())
		acct := newInputAccount(u, true)
		acct.ProxyURL = "http://" + proxy.Addr().String()
		c := newClaudeConversation()
		for n := 1; n <= 2; n++ {
			if events, _ := x.turn(t, context.Background(), acct, c); events[len(events)-1].Type != llm.EventFinish {
				t.Fatalf("ended with %+v", events[len(events)-1].Error)
			}
			c.answered(n, "a")
		}
		if got := u.kinds(); got != "http http" || u.handshakes != 0 {
			t.Errorf("sent %s after %d handshakes", got, u.handshakes)
		}
	})
}
