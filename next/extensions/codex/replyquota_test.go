package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

const sameUsage = `{
  "plan_type": "pro",
  "rate_limit": {
    "primary_window": {"used_percent": 42, "limit_window_seconds": 18000, "reset_at": 1794268800},
    "secondary_window": {"used_percent": 7.5, "limit_window_seconds": 604800, "reset_at": 1794668800}
  },
  "code_review_rate_limit": {
    "primary_window": {"used_percent": 4, "limit_window_seconds": 604800, "reset_at": 1794768800}
  },
  "additional_rate_limits": [{
    "limit_name": "GPT-5.3-Codex-Spark", "metered_feature": "codex_bengalfox",
    "rate_limit": {
      "primary_window": {"used_percent": 10, "limit_window_seconds": 18000, "reset_at": 1794260000},
      "secondary_window": {"used_percent": 3, "limit_window_seconds": 2592000, "reset_at": 1794270000}
    }
  }],
  "credits": {"has_credits": true, "unlimited": false, "balance": "12.50"}
}`

func usageHeaders() http.Header {
	h := http.Header{}
	for k, v := range map[string]string{
		"x-codex-active-limit": "codex_bengalfox", "x-codex-plan-type": "pro",
		"x-codex-primary-used-percent": "42", "x-codex-primary-window-minutes": "300", "x-codex-primary-reset-at": "1794268800",
		"x-codex-secondary-used-percent": "7.5", "x-codex-secondary-window-minutes": "10080", "x-codex-secondary-reset-at": "1794668800",
		"x-codex-bengalfox-limit-name":           "GPT-5.3-Codex-Spark",
		"x-codex-bengalfox-primary-used-percent": "10", "x-codex-bengalfox-primary-window-minutes": "300", "x-codex-bengalfox-primary-reset-at": "1794260000",
		"x-codex-bengalfox-secondary-used-percent": "3", "x-codex-bengalfox-secondary-window-minutes": "43200", "x-codex-bengalfox-secondary-reset-at": "1794270000",
		"x-codex-unnamed-primary-used-percent": "50", "x-codex-unnamed-primary-window-minutes": "300",
		"x-codex-credits-has-credits": "True", "x-codex-credits-unlimited": "False", "x-codex-credits-balance": "12.50",
	} {
		h.Set(k, v)
	}
	return h
}

var headerLimitIDs = []string{"five_hour", "weekly", "gpt_5_3_codex_spark_five_hour", "gpt_5_3_codex_spark_monthly", "credits"}

const rateLimitsFrame = `{"type":"codex.rate_limits","plan_type":"pro",
  "rate_limits":{"allowed":true,"limit_reached":false,
    "primary":{"used_percent":42,"window_minutes":300,"reset_after_seconds":60,"reset_at":1794268800},
    "secondary":{"used_percent":7.5,"window_minutes":10080,"reset_at":1794668800}},
  "code_review_rate_limits":{"primary":{"used_percent":4,"window_minutes":10080,"reset_at":1794768800}},
  "additional_rate_limits":{"GPT-5.3-Codex-Spark":{
    "primary":{"used_percent":10,"window_minutes":300,"reset_at":1794260000},
    "secondary":{"used_percent":3,"window_minutes":43200,"reset_at":1794270000}}},
  "credits":{"has_credits":true,"unlimited":false,"balance":"12.50"},"promo":null}`

var frameLimitIDs = []string{"five_hour", "weekly", "code_review_weekly", "gpt_5_3_codex_spark_five_hour", "gpt_5_3_codex_spark_monthly", "credits"}

func operationLimits(t *testing.T, ids []string) *llm.Quota {
	t.Helper()
	srv := codextest.New(t)
	srv.Usage = sameUsage
	q, e := readQuota(t, testAccount(srv, subscription(srv.IssueToken("text"), "")))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	out := &llm.Quota{Plan: q.Plan, PlanTier: q.PlanTier}
	for _, id := range ids {
		i := slices.IndexFunc(q.Limits, func(l llm.QuotaLimit) bool { return l.ID == id })
		if i < 0 {
			t.Fatalf("the quota operation has no limit %q: %+v", id, q.Limits)
		}
		out.Limits = append(out.Limits, q.Limits[i])
	}
	return out
}

type quotaHost struct {
	*host.Extension
	reported *llm.Quota
}

func startCodex(t *testing.T) *quotaHost {
	t.Helper()
	h := &quotaHost{}
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard,
		ReplyQuota: func(_, _ string, q *protocol.Quota, _ time.Time) { h.reported = q }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	h.Extension = ext
	return h
}

func (h *quotaHost) until(t *testing.T, next func() llm.Event) []llm.Event {
	t.Helper()
	var evs []llm.Event
	for len(evs) < 100 {
		ev := next()
		ev.AccountQuota, h.reported = h.reported, nil
		evs = append(evs, ev)
		if ev.Terminal() {
			return evs
		}
	}
	t.Fatalf("no terminal event: %+v", evs)
	return nil
}

func assertCarried(t *testing.T, evs []llm.Event, carrier string, want *llm.Quota) {
	t.Helper()
	var types []string
	var got *llm.Quota
	for _, ev := range evs {
		if ev.AccountQuota != nil {
			types, got = append(types, ev.Type), ev.AccountQuota
		}
	}
	if carrier == "" {
		if len(types) != 0 {
			t.Errorf("account_quota on %v = %+v, want none", types, got)
		}
		return
	}
	if !slices.Equal(types, []string{carrier}) {
		t.Fatalf("account_quota on %v, want only %s; events %+v", types, carrier, evs)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("account_quota = %+v\nwant the quota operation's %+v", got, want)
	}
}

func apiKeyCred(srv *codextest.Server) *protocol.Credential {
	return &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueToken("text")}
}

func TestReplyHeadersReportTheQuotaOperationsLimits(t *testing.T) {
	ext := startCodex(t)
	want := operationLimits(t, headerLimitIDs)
	siwc := func(srv *codextest.Server) *protocol.Credential { return siwcCred(srv.IssueToken("text"), "r") }
	subscribed := func(behaviour string) func(*codextest.Server) *protocol.Credential {
		return func(srv *codextest.Server) *protocol.Credential { return subscription(srv.IssueToken(behaviour), "") }
	}
	for _, c := range []struct {
		name    string
		cred    func(*codextest.Server) *protocol.Credential
		headers http.Header
		last    string
		carrier string
	}{
		{"reply", subscribed("text"), usageHeaders(), llm.EventFinish, llm.EventResponseStart},
		{"usage limit", subscribed("usage_limit"), usageHeaders(), llm.EventError, llm.EventError},
		{"no headers", subscribed("text"), nil, llm.EventFinish, ""},
		{"refused without headers", subscribed("usage_limit"), nil, llm.EventError, ""},
		{"API key", apiKeyCred, usageHeaders(), llm.EventFinish, ""},
		{"SIWC", siwc, usageHeaders(), llm.EventFinish, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := codextest.New(t)
			srv.ReplyHeaders = c.headers
			req := wsRequest(t, `{"model":"gpt-test","stream":true,"input":"hi"}`)
			req.Stream = true
			s := ext.Generate(context.Background(), testAccount(srv, c.cred(srv)), req)
			evs := ext.until(t, s.Next)
			if got := evs[len(evs)-1].Type; got != c.last {
				t.Fatalf("ended with %s, want %s: %+v", got, c.last, evs[len(evs)-1].Error)
			}
			assertCarried(t, evs, c.carrier, want)
		})
	}
}

func sseUpstream(t *testing.T, headers http.Header, status int, frames ...string) protocol.Account {
	t.Helper()
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range headers {
			w.Header()[k] = v
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
		} else {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		for _, f := range frames {
			if status == http.StatusOK {
				io.WriteString(w, "data: "+strings.ReplaceAll(f, "\n", "")+"\n\n")
			} else {
				io.WriteString(w, f)
			}
		}
	})))
	t.Cleanup(srv.Close)
	return protocol.Account{ID: "codex", Settings: []byte(`{"base_url":"` + srv.URL + `"}`), Credential: subscription("access", "")}
}

const completedFrame = `{"type":"response.completed","response":{"id":"r","status":"completed","model":"gpt-test","output":[]}}`

func TestStreamedQuotaReachesTheRightEvent(t *testing.T) {
	ext := startCodex(t)
	for _, c := range []struct {
		name    string
		headers http.Header
		frames  []string
		carrier string
		ids     []string
	}{
		{"refused before content", usageHeaders(), []string{createdFrame, overloadedFrame}, llm.EventError, headerLimitIDs},
		{"rate limits event", nil, []string{createdFrame, itemAddedFrame, textDeltaFrame, rateLimitsFrame, completedFrame}, llm.EventFinish, frameLimitIDs},
		{"rate limits event then refusal", nil, []string{createdFrame, rateLimitsFrame, overloadedFrame}, llm.EventError, frameLimitIDs},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := ext.Generate(context.Background(), sseUpstream(t, c.headers, http.StatusOK, c.frames...), wsRequest(t, `{"model":"gpt-test","stream":true,"input":"hi"}`))
			assertCarried(t, ext.until(t, s.Next), c.carrier, operationLimits(t, c.ids))
		})
	}
}

func TestHeaderQuotaLeavesOutWhatItCannotShape(t *testing.T) {
	h := usageHeaders()
	h.Set("x-codex-bengalfox-limit-name", "Some feature pool")
	h.Set("x-codex-primary-window-minutes", "0")
	h.Del("x-codex-secondary-used-percent")
	h.Del("x-codex-credits-unlimited")
	h.Del("x-codex-credits-balance")
	h.Del("x-codex-credits-has-credits")
	if q := headerQuota(h); q != nil {
		t.Errorf("quota = %+v, want nothing", q)
	}
}

func TestHeaderQuotaLeavesOutAWindowWithoutAReset(t *testing.T) {
	h := usageHeaders()
	h.Del("x-codex-secondary-reset-at")
	h.Set("x-codex-bengalfox-primary-reset-at", "0")
	q := headerQuota(h)
	if q == nil {
		t.Fatal("no quota")
	}
	var ids []string
	for _, l := range q.Limits {
		ids = append(ids, l.ID)
	}
	if want := []string{"five_hour", "gpt_5_3_codex_spark_monthly", "credits"}; !slices.Equal(ids, want) {
		t.Errorf("limits %v, want %v: a window that names no reset is left out", ids, want)
	}
}

func TestEndpointRepliesReportQuota(t *testing.T) {
	ext := startCodex(t)
	want := operationLimits(t, headerLimitIDs)
	req := llm.Request{Model: "gpt-test", Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: []byte(`{"model":"gpt-test","input":[]}`)}}
	for status, c := range map[int]struct{ body, carrier string }{
		http.StatusOK:              {`{"output":[]}`, llm.EventResponseStart},
		http.StatusTooManyRequests: {`{"error":{"type":"usage_limit_reached"}}`, llm.EventError},
	} {
		srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for k, v := range usageHeaders() {
				w.Header()[k] = v
			}
			w.WriteHeader(status)
			io.WriteString(w, c.body)
		})))
		t.Cleanup(srv.Close)
		account := protocol.Account{ID: "codex", Settings: []byte(`{"base_url":"` + srv.URL + `"}`), Credential: subscription("access", "")}
		s := ext.Endpoint(context.Background(), account, req)
		assertCarried(t, ext.until(t, s.Next), c.carrier, want)
	}
}

func socketTurn(t *testing.T, ext *quotaHost, cred *protocol.Credential, frames ...string) []llm.Event {
	t.Helper()
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		for _, frame := range frames {
			_ = c.Write(context.Background(), websocket.MessageText, []byte(frame))
		}
	}
	account := protocol.Account{ID: "a", Settings: []byte(`{"websockets":true,"base_url":"` + f.URL + `"}`), Credential: cred}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	session, e := ext.OpenSession(ctx, account, protocol.SessionInfo{Format: protocol.SessionOpenAIResponses})
	if e != nil {
		t.Fatalf("open session: %+v", e)
	}
	t.Cleanup(session.Close)
	return ext.until(t, session.Turn(ctx, account, wsRequest(t, `{"model":"gpt-test","input":[]}`)).Next)
}

func TestSocketFramesReportQuota(t *testing.T) {
	ext := startCodex(t)
	subscribed := subscription("access", "")
	refusedFrame := `{"type":"error","status_code":429,"error":{"type":"usage_limit_reached","message":"limit"},"headers":{
		"x-codex-primary-used-percent":"42","x-codex-primary-window-minutes":300,"x-codex-primary-reset-at":"1794268800"}}`
	otherLimit := `{"type":"codex.rate_limits","metered_limit_name":"codex_bengalfox",
		"rate_limits":{"primary":{"used_percent":99,"window_minutes":300,"reset_at":1794268800}},
		"credits":{"has_credits":true,"unlimited":false,"balance":"12.50"}}`
	withoutPlan := func(ids ...string) *llm.Quota {
		q := operationLimits(t, ids)
		q.Plan, q.PlanTier = "", ""
		return q
	}
	used, balance := 99.0, 12.5
	otherLimitQuota := &llm.Quota{Limits: []llm.QuotaLimit{
		{ID: "codex_bengalfox_five_hour", Label: "codex_bengalfox 5-hour limit", UsedPercent: &used, ResetsAt: 1794268800, WindowSeconds: 18000, Feature: true},
		{ID: "credits", Label: "Credit balance", Remaining: &balance, Unit: "credits", Paid: true},
	}}
	for _, c := range []struct {
		name    string
		cred    *protocol.Credential
		frames  []string
		last    string
		carrier string
		want    *llm.Quota
	}{
		{"finished turn", subscribed, []string{rateLimitsFrame, createdFrame, completedFrame}, llm.EventFinish, llm.EventResponseStart, operationLimits(t, frameLimitIDs)},
		{"failed turn", subscribed, []string{createdFrame, rateLimitsFrame, overloadedFrame}, llm.EventError, llm.EventError, operationLimits(t, frameLimitIDs)},
		{"error frame headers", subscribed, []string{refusedFrame}, llm.EventError, llm.EventError, withoutPlan("five_hour")},
		{"another metered limit", subscribed, []string{createdFrame, otherLimit, completedFrame}, llm.EventFinish, llm.EventResponseStart, otherLimitQuota},
		{"another metered limit after content", subscribed, []string{createdFrame, itemAddedFrame, textDeltaFrame, otherLimit, completedFrame}, llm.EventFinish, llm.EventFinish, otherLimitQuota},
		{"no frame", subscribed, []string{createdFrame, completedFrame}, llm.EventFinish, "", nil},
		{"API key", &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}, []string{createdFrame, rateLimitsFrame, completedFrame}, llm.EventFinish, "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			evs := socketTurn(t, ext, c.cred, c.frames...)
			if got := evs[len(evs)-1].Type; got != c.last {
				t.Fatalf("ended with %s, want %s: %+v", got, c.last, evs[len(evs)-1].Error)
			}
			assertCarried(t, evs, c.carrier, c.want)
		})
	}
}

func TestRefusedSocketHandshakeReportsQuota(t *testing.T) {
	ext := startCodex(t)
	account := sseUpstream(t, usageHeaders(), http.StatusTooManyRequests, `{"error":{"type":"usage_limit_reached"}}`)
	account.Settings = append(account.Settings[:len(account.Settings)-1], `,"websockets":true}`...)
	session, e := ext.OpenSession(context.Background(), account, protocol.SessionInfo{Format: protocol.SessionOpenAIResponses})
	if e != nil {
		t.Fatalf("open session: %+v", e)
	}
	t.Cleanup(session.Close)
	s := session.Turn(context.Background(), account, wsRequest(t, `{"model":"gpt-test","input":[]}`))
	assertCarried(t, ext.until(t, s.Next), llm.EventError, operationLimits(t, headerLimitIDs))
}
