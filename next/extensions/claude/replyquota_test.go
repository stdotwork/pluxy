package main

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const sameUsage = `{
  "five_hour": {"utilization": 37.0, "resets_at": "2026-11-09T15:00:00Z"},
  "seven_day": {"utilization": 7.0, "resets_at": "2026-11-14T09:00:00Z"}
}`

func unifiedHeaders(t *testing.T) map[string]string {
	return map[string]string{
		h5hStatus: "allowed", h5hUtilization: "0.37", h5hReset: strconv.FormatInt(at(t, "2026-11-09T15:00:00Z"), 10),
		h7dStatus: "allowed", h7dUtilization: "0.07", h7dReset: strconv.FormatInt(at(t, "2026-11-14T09:00:00Z"), 10),
		h7dOIStatus: "rejected", "Anthropic-Ratelimit-Unified-7d_oi-Utilization": "1", h7dOIReset: "1794646800",
		hOverageStatus: "rejected", hOverageReset: "1796083200",
	}
}

func replying(srv *claudetest.Server, status int, headers map[string]string) {
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"limit reached"}}`)
			return
		}
		if r.Header.Get("Accept") == "text/event-stream" {
			claudetest.StreamText(w, "Hi")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	}
}

func startReportingExtension(t *testing.T) (*host.Extension, func(*testing.T, *host.Stream) []llm.Event) {
	t.Helper()
	var reported *llm.Quota
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{
		ReplyQuota: func(_, _ string, q *protocol.Quota, _ time.Time) { reported = q }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	return ext, func(t *testing.T, s *host.Stream) []llm.Event {
		t.Helper()
		var evs []llm.Event
		for len(evs) < 100 {
			ev := s.Next()
			ev.AccountQuota, reported = reported, nil
			evs = append(evs, ev)
			if ev.Terminal() {
				return evs
			}
		}
		t.Fatalf("no terminal event: %+v", evs)
		return nil
	}
}

func carried(evs []llm.Event) (types []string, q *llm.Quota) {
	for _, ev := range evs {
		if ev.AccountQuota != nil {
			types, q = append(types, ev.Type), ev.AccountQuota
		}
	}
	return types, q
}

func chat(stream bool) llm.Request {
	req := claudeRequest("claude-test", `{"model":"claude-test","max_tokens":10,"stream":`+strconv.FormatBool(stream)+`,"messages":[{"role":"user","content":"hi"}]}`)
	req.Stream = stream
	return req
}

func TestReplyHeadersReportTheQuotaOperationsLimits(t *testing.T) {
	ext, reportingEvents := startReportingExtension(t)
	srv := claudetest.New(t)
	srv.Usage = sameUsage
	acct := subscriptionAccount(srv)
	reported, e := readQuota(t, acct)
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	setup := acct
	setup.Credential = &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.SetupToken()}
	for _, c := range []struct {
		name    string
		account protocol.Account
		status  int
		stream  bool
		carrier string
	}{
		{"streamed", acct, 200, true, llm.EventResponseStart},
		{"not streamed", acct, 200, false, llm.EventResponseStart},
		{"setup token", setup, 200, true, llm.EventResponseStart},
		{"refused", acct, 429, true, llm.EventError},
	} {
		t.Run(c.name, func(t *testing.T) {
			replying(srv, c.status, unifiedHeaders(t))
			types, q := carried(reportingEvents(t, ext.Generate(context.Background(), c.account, chat(c.stream))))
			if !slices.Equal(types, []string{c.carrier}) {
				t.Fatalf("account_quota on %v, want only %s", types, c.carrier)
			}
			if len(q.Limits) != len(reported.Limits)+1 || !reflect.DeepEqual(q.Limits[:len(reported.Limits)], reported.Limits) {
				t.Fatalf("account_quota = %+v, want the quota operation's limits %+v and the 7d_oi window", q, reported.Limits)
			}
			if extra := q.Limits[len(q.Limits)-1]; extra.ID != "seven_day_overage_included" || !extra.Feature || !near(extra.UsedPercent, 100) || extra.ResetsAt != 1794646800 {
				t.Errorf("7d_oi window = %+v", extra)
			}
		})
	}
}

func TestReplyQuotaIsTimedWhenTheHeadersArrive(t *testing.T) {
	var read time.Time
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{
		ReplyQuota: func(_, _ string, _ *protocol.Quota, at time.Time) { read = at }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	srv := claudetest.New(t)
	bodySent := make(chan time.Time, 1)
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		for k, v := range unifiedHeaders(t) {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(300 * time.Millisecond)
		bodySent <- time.Now()
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	}
	s := ext.Generate(context.Background(), subscriptionAccount(srv), chat(false))
	for ev := s.Next(); !ev.Terminal(); ev = s.Next() {
	}
	if sent := <-bodySent; read.IsZero() || !read.Before(sent.Add(-200*time.Millisecond)) {
		t.Fatalf("quota read at %v, want the time the headers came, before the body sent at %v", read, sent)
	}
}

func TestCompactionReplyReportsQuota(t *testing.T) {
	srv := claudetest.New(t)
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		w.Header().Set(h5hUtilization, "0.5")
		w.Header().Set(h5hReset, "1794236400")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"compaction","content":"summary"}],"stop_reason":"compaction","usage":{"input_tokens":1,"output_tokens":1}}`)
	}
	req := llm.Request{Model: "claude-opus-5-5", Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact,
		Body: []byte(`{"model":"claude-opus-5-5","input":"hi"}`)}}
	ext, reportingEvents := startReportingExtension(t)
	evs := reportingEvents(t, ext.Endpoint(context.Background(), subscriptionAccount(srv), req))
	types, q := carried(evs)
	if !slices.Equal(types, []string{llm.EventResponseStart}) || len(q.Limits) != 1 || q.Limits[0].ID != "five_hour" || !near(q.Limits[0].UsedPercent, 50) {
		t.Fatalf("account_quota on %v = %+v; events %+v", types, q, evs)
	}
}

func TestReplyWithoutQuotaToReport(t *testing.T) {
	ext, reportingEvents := startReportingExtension(t)
	srv := claudetest.New(t)
	for _, c := range []struct {
		name    string
		account protocol.Account
		headers map[string]string
	}{
		{"no headers", subscriptionAccount(srv), nil},
		{"no utilization", subscriptionAccount(srv), map[string]string{h5hStatus: "allowed", h5hReset: "1794236400"}},
		{"no reset", subscriptionAccount(srv), map[string]string{h7dStatus: "rejected", h7dUtilization: "1", h5hUtilization: "0.1", h5hReset: "soon"}},
		{"API key", fakeAccount(srv), unifiedHeaders(t)},
	} {
		for _, status := range []int{200, 429} {
			replying(srv, status, c.headers)
			evs := reportingEvents(t, ext.Generate(context.Background(), c.account, chat(true)))
			if types, q := carried(evs); len(types) != 0 {
				t.Errorf("%s, status %d: account_quota on %v = %+v", c.name, status, types, q)
			}
		}
	}
}

func TestHeaderQuotaPercent(t *testing.T) {
	for _, c := range []struct {
		utilization, status string
		want                float64
	}{
		{"", "rejected", 100},
		{"nonsense", "Rejected", 100},
		{"1.02", "rejected", 100},
		{"0.98", "rejected", 100},
		{"0.0", "allowed", 0},
		{"0.53", "allowed_warning", 53},
	} {
		q := headerQuota(http.Header{h7dUtilization: {c.utilization}, h7dStatus: {c.status}, h7dReset: {"1794646800"}})
		if q == nil || len(q.Limits) != 1 || q.Limits[0].ID != "seven_day" || !near(q.Limits[0].UsedPercent, c.want) {
			t.Errorf("utilization %q, status %q: %+v; want seven_day at %v", c.utilization, c.status, q, c.want)
		}
	}
}

func TestHeaderQuotaReadsTheOverageIncludedWindow(t *testing.T) {
	q := headerQuota(http.Header{
		h7dOIStatus: {"allowed"}, h7dOIUtilization: {"0.12"}, h7dOIReset: {"1794646800"},
		hOverageStatus: {"allowed"}, "Anthropic-Ratelimit-Unified-Overage-Utilization": {"0.5"}, hOverageReset: {"1796083200"},
	})
	if q == nil || len(q.Limits) != 1 {
		t.Fatalf("limits = %+v, want only the 7d_oi window: extra usage is read from the usage endpoint, with its amounts", q)
	}
	if l := q.Limits[0]; l.ID != "seven_day_overage_included" || !l.Feature || !near(l.UsedPercent, 12) || l.ResetsAt != 1794646800 {
		t.Errorf("limit = %+v", l)
	}
}

func TestHeaderQuotaReadsExtraUsageOnceThePlanIsUsedUp(t *testing.T) {
	out := func(extra map[string]string) http.Header {
		h := http.Header{h5hStatus: {"rejected"}, h5hUtilization: {"1.0"}, h5hReset: {"1794236400"}, hUnifiedStatus: {"rejected"}}
		for k, v := range extra {
			h.Set(k, v)
		}
		return h
	}
	for _, c := range []struct {
		name   string
		header http.Header
		want   *protocol.QuotaLimit
	}{
		{"extra usage in use", out(map[string]string{hOverageStatus: "allowed", hOverageUtilization: "0.25", hOverageReset: "1796083200"}),
			&protocol.QuotaLimit{ID: "extra_usage", Label: "Extra usage", Paid: true, UsedPercent: percentOf(25), ResetsAt: 1796083200}},
		{"extra usage without a cap", out(map[string]string{hOverageStatus: "allowed_warning"}),
			&protocol.QuotaLimit{ID: "extra_usage", Label: "Extra usage", Paid: true, Unlimited: true}},
		{"extra usage refused", out(map[string]string{hOverageStatus: "rejected", hOverageReason: "out_of_credits"}),
			&protocol.QuotaLimit{ID: "extra_usage", Label: "Extra usage", Paid: true, Note: "Not available: out_of_credits."}},
		{"no overage header", out(nil), nil},
		{"rejected window below full utilization", http.Header{h5hStatus: {"rejected"}, h5hUtilization: {"0.99"}, h5hReset: {"1794236400"}, hOverageStatus: {"allowed"}},
			&protocol.QuotaLimit{ID: "extra_usage", Label: "Extra usage", Paid: true, Unlimited: true}},
		{"overage in use under an allowed unified status", http.Header{hUnifiedStatus: {"allowed"}, hRepresentative: {"five_hour"}, hUnifiedReset: {"1794236400"},
			hOverageStatus: {"allowed"}, hOverageInUse: {"true"}}, &protocol.QuotaLimit{ID: "extra_usage", Label: "Extra usage", Paid: true, Unlimited: true}},
		{"plan allowed, overage only offered", http.Header{hUnifiedStatus: {"allowed"}, hRepresentative: {"five_hour"}, hUnifiedReset: {"1794236400"},
			hOverageStatus: {"allowed"}, hOverageInUse: {"false"}}, nil},
		{"plan has room", http.Header{h5hStatus: {"allowed"}, h5hUtilization: {"0.3"}, h5hReset: {"1794236400"}, hOverageStatus: {"allowed"}, hOverageUtilization: {"0.25"}}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got *protocol.QuotaLimit
			if q := headerQuota(c.header); q != nil {
				for i := range q.Limits {
					if q.Limits[i].ID == "extra_usage" {
						got = &q.Limits[i]
					}
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("extra_usage = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestHeaderQuotaTakesTheClaimedWindowFromTheUnifiedReset(t *testing.T) {
	q := headerQuota(http.Header{hUnifiedStatus: {"rejected"}, hRepresentative: {"five_hour"}, hUnifiedReset: {"1794236400"},
		hOverageStatus: {"allowed"}, hOverageUtilization: {"0.1"}})
	if q == nil || len(q.Limits) != 2 {
		t.Fatalf("limits = %+v, want the five_hour window and extra usage", q)
	}
	if l := q.Limits[0]; l.ID != "five_hour" || !near(l.UsedPercent, 100) || l.ResetsAt != 1794236400 {
		t.Errorf("window = %+v, want five_hour used up until the unified reset", l)
	}
	if l := q.Limits[1]; l.ID != "extra_usage" || !l.Paid || !near(l.UsedPercent, 10) {
		t.Errorf("extra usage = %+v", l)
	}
}

func percentOf(v float64) *float64 { return &v }

func TestHeaderQuotaHoldsTheClaimedWindow(t *testing.T) {
	for _, c := range []struct {
		name   string
		header http.Header
		id     string
		models bool
	}{
		{"rejected window below full utilization", http.Header{h5hStatus: {"rejected"}, h5hUtilization: {"0.99"}, h5hReset: {"1794236400"}, hOverageStatus: {"allowed"}}, "five_hour", false},
		{"overage in use, five_hour claimed", http.Header{hUnifiedStatus: {"allowed"}, hRepresentative: {"five_hour"}, hUnifiedReset: {"1794236400"},
			hOverageStatus: {"allowed"}, hOverageInUse: {"true"}}, "five_hour", false},
		{"Sonnet's weekly window claimed", http.Header{hUnifiedStatus: {"rejected"}, hRepresentative: {"seven_day_sonnet"}, hUnifiedReset: {"1794236400"},
			hOverageStatus: {"allowed"}}, "seven_day_sonnet", true},
		{"Opus's weekly window claimed", http.Header{hUnifiedStatus: {"rejected"}, hRepresentative: {"seven_day_opus"}, hUnifiedReset: {"1794236400"},
			hOverageStatus: {"allowed"}}, "seven_day_opus", true},
		{"Fable's weekly window claimed", http.Header{hUnifiedStatus: {"rejected"}, hRepresentative: {"seven_day_fable"}, hUnifiedReset: {"1794236400"},
			hOverageStatus: {"allowed"}}, "seven_day_fable", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := headerQuota(c.header)
			if q == nil {
				t.Fatal("no quota")
			}
			var got *protocol.QuotaLimit
			for i := range q.Limits {
				if q.Limits[i].ID == c.id {
					got = &q.Limits[i]
				}
			}
			if got == nil || !near(got.UsedPercent, 100) || got.ResetsAt != 1794236400 || (len(got.Models) > 0) != c.models {
				t.Errorf("%s = %+v in %+v, want it used up until 1794236400", c.id, got, q.Limits)
			}
		})
	}
}
