package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func meterFor(t *testing.T) (*meter, *usage.Store) {
	t.Helper()
	store, err := usage.Open(usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return &meter{store: store, start: time.Now()}, store
}

func attemptOn(m *meter, n int) {
	m.attempt(route.Attempt{Account: fmt.Sprint("a", n), Public: fmt.Sprintf("acc_%d", n), Extension: "ext", Model: "up"}, "trace")
}

func onlyEvent(t *testing.T, s *usage.Store) usage.Event {
	t.Helper()
	ev := s.Events(usage.Filter{}, 0, 10).Events
	if len(ev) != 1 {
		t.Fatalf("events: %+v", ev)
	}
	return ev[0]
}

func TestMeterNamesThePausedProviderOfARequestNoAccountTook(t *testing.T) {
	m, s := meterFor(t)
	m.fail(&llm.Error{Code: llm.CodeUnavailable, Status: 503, ProviderCode: route.ProviderPaused, Paused: "pluxy/claude"}, 503)
	if got := onlyEvent(t, s); got.Provider != "pluxy/claude" || got.Account != "" {
		t.Errorf("event provider %q account %q, want pluxy/claude and no account", got.Provider, got.Account)
	}
}

func TestMeterRecordsLeftOut(t *testing.T) {
	m, s := meterFor(t)
	until := time.Unix(1_800_000_000, 0).UTC()
	var left []llm.LeftOut
	for i := range 10 {
		left = append(left, llm.LeftOut{ID: fmt.Sprint("config-", i), Account: fmt.Sprintf("acc_%d", i), State: "cooling", Until: &until})
	}
	m.fail(&llm.Error{Code: llm.CodeRateLimit, Routed: &llm.Explain{Tried: []llm.Tried{}, LeftOut: left}}, 429)
	e := onlyEvent(t, s)
	b, _ := json.Marshal(e)
	if e.Account != "" || e.Attempts != 0 || len(e.LeftOut) != 8 || strings.Contains(string(b), "config-") {
		t.Fatalf("event %s", b)
	}
	for i, l := range e.LeftOut {
		if l.Account != fmt.Sprintf("acc_%d", i) || l.State != "cooling" || l.Until == nil || !l.Until.Equal(until) || l.ID != "" {
			t.Errorf("left_out[%d] = %+v", i, l)
		}
	}
	if !strings.Contains(string(b), `"left_out":[{"account":"acc_0","state":"cooling","until":"2027-01-15T08:00:00Z"}`) {
		t.Errorf("event %s, want left_out with account, state and until", b)
	}

	m, s = meterFor(t)
	attemptOn(m, 1)
	m.fail(&llm.Error{Code: llm.CodeRateLimit, Routed: &llm.Explain{Tried: []llm.Tried{}, LeftOut: []llm.LeftOut{}}}, 429)
	if b, _ := json.Marshal(onlyEvent(t, s)); strings.Contains(string(b), "left_out") {
		t.Errorf("event %s, want no left_out", b)
	}
}

func TestMeterOneSuccessfulAttemptStoresNoTried(t *testing.T) {
	m, s := meterFor(t)
	attemptOn(m, 1)
	m.finish(llm.Event{})
	e := onlyEvent(t, s)
	b, _ := json.Marshal(e)
	if e.Attempts != 1 || e.Tried != nil || strings.Contains(string(b), `"tried"`) {
		t.Fatalf("event %s", b)
	}
}

func TestMeterKeepsTheLastStepApartFromSentAndServedModels(t *testing.T) {
	for _, fail := range []bool{false, true} {
		m, s := meterFor(t)
		m.ev.Model = "daily"
		m.attempt(route.Attempt{Step: 1, ChainModel: "first", Model: "fast"}, "trace")
		m.attemptFailed(llm.Tried{Result: "rate_limit", Model: "fast"})
		m.attempt(route.Attempt{Step: 2, ChainModel: "reserve", Model: "slow"}, "trace")
		if fail {
			m.fail(&llm.Error{Code: llm.CodeUpstream}, 500)
		} else {
			m.response(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Model: "slow-2026"}})
			m.finish(llm.Event{})
		}
		e := onlyEvent(t, s)
		if e.Model != "daily" || e.ChainStep != 2 || e.ChainModel != "reserve" || e.UpstreamModel != "slow" || e.Failed != fail || (!fail && e.ServedModel != "slow-2026") {
			t.Fatalf("recorded %+v", e)
		}
	}
}

func TestMeterOneFailedAttemptStoresOneEntry(t *testing.T) {
	m, s := meterFor(t)
	attemptOn(m, 1)
	m.attemptFailed(llm.Tried{Account: "acc_1", Provider: "ext", Model: "up", Result: "rate_limit"})
	m.fail(&llm.Error{Code: llm.CodeRateLimit}, 429)
	e := onlyEvent(t, s)
	want := []llm.Tried{{Account: "acc_1", Provider: "ext", Model: "up", Result: "rate_limit"}}
	if e.Attempts != 1 || !slices.Equal(withoutTimes(e.Tried), want) {
		t.Fatalf("event %+v", e)
	}
}

func TestMeterFallbackListsEveryAttemptEndingOk(t *testing.T) {
	m, s := meterFor(t)
	attemptOn(m, 1)
	m.attemptFailed(llm.Tried{Account: "acc_1", Provider: "ext", Model: "up", Result: "rate_limit"})
	attemptOn(m, 2)
	m.finish(llm.Event{})
	e := onlyEvent(t, s)
	want := []llm.Tried{{Account: "acc_1", Provider: "ext", Model: "up", Result: "rate_limit"},
		{Account: "acc_2", Provider: "ext", Model: "up", Result: "ok"}}
	if e.Attempts != 2 || !slices.Equal(withoutTimes(e.Tried), want) {
		t.Fatalf("event %+v", e)
	}
}

func withoutTimes(tried []llm.Tried) []llm.Tried {
	out := slices.Clone(tried)
	for i := range out {
		out[i].StartMS, out[i].TookMS = 0, 0
	}
	return out
}

func TestMeterTimesEachAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, s := meterFor(t)
		m.start = time.Now()
		time.Sleep(20 * time.Millisecond)
		attemptOn(m, 1)
		time.Sleep(300 * time.Millisecond)
		m.attemptFailed(llm.Tried{Account: "acc_1", Provider: "ext", Model: "up", Result: "rate_limit"})
		time.Sleep(10 * time.Millisecond)
		attemptOn(m, 2)
		time.Sleep(2 * time.Second)
		m.finish(llm.Event{})
		e := onlyEvent(t, s)
		if len(e.Tried) != 2 || e.Tried[0].StartMS != 20 || e.Tried[0].TookMS != 300 || e.Tried[1].StartMS != 330 || e.Tried[1].TookMS != 2000 || e.LatencyMS != 2330 {
			t.Fatalf("tried %+v in %d ms", e.Tried, e.LatencyMS)
		}
	})
}

func TestMeterStreamBrokenAfterItBeganEndsWithTheErrorCode(t *testing.T) {
	m, s := meterFor(t)
	attemptOn(m, 1)
	m.fail(&llm.Error{Code: llm.CodeUpstream}, 200)
	e := onlyEvent(t, s)
	want := []llm.Tried{{Account: "acc_1", Provider: "ext", Model: "up", Result: llm.CodeUpstream}}
	if e.Attempts != 1 || !slices.Equal(withoutTimes(e.Tried), want) {
		t.Fatalf("event %+v", e)
	}
}

func TestMeterResultIsNeverAnExtensionsText(t *testing.T) {
	m, s := meterFor(t)
	attemptOn(m, 1)
	m.fail(&llm.Error{Code: "text-an-extension-chose"}, 200)
	e := onlyEvent(t, s)
	if len(e.Tried) != 1 || e.Tried[0].Result != "error" {
		t.Fatalf("tried %+v, want one entry with the result error", e.Tried)
	}
}

func TestMeterBoundsTriedToFirst15AndLast(t *testing.T) {
	m, s := meterFor(t)
	for i := 1; i <= 20; i++ {
		attemptOn(m, i)
		if i < 20 {
			m.attemptFailed(llm.Tried{Account: fmt.Sprintf("acc_%d", i), Provider: "ext", Model: "up", Result: "rate_limit"})
		}
	}
	m.finish(llm.Event{})
	e := onlyEvent(t, s)
	if e.Attempts != 20 || len(e.Tried) != 16 {
		t.Fatalf("attempts %d, %d entries", e.Attempts, len(e.Tried))
	}
	for i := 0; i < 15; i++ {
		if e.Tried[i].Account != fmt.Sprintf("acc_%d", i+1) {
			t.Fatalf("entry %d = %+v", i, e.Tried[i])
		}
	}
	if last := e.Tried[15]; last.Account != "acc_20" || last.Result != "ok" {
		t.Fatalf("last entry %+v", last)
	}
}

type eventStream struct {
	events []llm.Event
	closed bool
}

func (s *eventStream) Next() llm.Event {
	ev := s.events[0]
	s.events = s.events[1:]
	return ev
}

func (s *eventStream) Close() { s.closed = true }

func fixedPrice(p usage.Price) PriceFunc {
	return func(string, json.RawMessage, string) (usage.Price, bool) { return p, true }
}

func rate(v float64) *float64 { return &v }

func i64(v int64) *int64 { return &v }

func TestMeterRecordsCostAndAppliedPriceOfASuccessfulAttempt(t *testing.T) {
	m, s := meterFor(t)
	var gotExtension, gotModel string
	var gotSettings json.RawMessage
	m.price = func(extension string, settings json.RawMessage, model string) (usage.Price, bool) {
		gotExtension, gotSettings, gotModel = extension, settings, model
		return usage.Price{Model: "up", Source: usage.SourceModelsDev, Rates: usage.Rates{Input: 2, Output: 10, CacheRead: rate(0.2)}}, true
	}
	m.attempt(route.Attempt{Account: "a1", Public: "acc_1", Extension: "ext", Model: "up", Kind: "oauth", Settings: json.RawMessage(`{"vertex":{}}`)}, "trace")
	m.finish(llm.Event{Usage: &llm.Usage{InputTokens: i64(1_000_000), CachedInputTokens: i64(500_000), OutputTokens: i64(100_000)}})
	e := onlyEvent(t, s)
	if gotExtension != "ext" || gotModel != "up" || string(gotSettings) != `{"vertex":{}}` {
		t.Errorf("price asked for %q %s %q", gotExtension, gotSettings, gotModel)
	}
	if e.CostUSD == nil || *e.CostUSD != 2.1 || e.CostMissing != "" || e.AccountKind != "oauth" {
		t.Fatalf("event %+v", e)
	}
	if e.Price == nil || e.Price.Model != "up" || e.Price.Source != usage.SourceModelsDev || e.Price.Input != 2 || e.Price.Output != 10 {
		t.Fatalf("price %+v", e.Price)
	}
	if sum := s.Summarize(usage.Filter{}, time.Minute, 1); sum.CostUSD != 0 || sum.SubscriptionCostUSD != 2.1 {
		t.Fatalf("totals %+v, want the cost of an oauth account counted as subscription cost", sum.Totals)
	}
}

func TestMeterPricesAFailedAttemptThatUsedTokens(t *testing.T) {
	m, s := meterFor(t)
	m.price = fixedPrice(usage.Price{Rates: usage.Rates{Input: 1, Output: 1}})
	attemptOn(m, 1)
	m.fail(&llm.Error{Code: llm.CodeUpstream, Usage: &llm.Usage{InputTokens: i64(1_000_000), OutputTokens: i64(1_000_000)}}, 200)
	if e := onlyEvent(t, s); e.CostUSD == nil || *e.CostUSD != 2 || !e.Failed {
		t.Fatalf("event %+v", e)
	}
}

func TestMeterSaysWhyARecordHasNoCost(t *testing.T) {
	tokens := &llm.Usage{InputTokens: i64(10), OutputTokens: i64(10)}
	cases := []struct {
		name    string
		price   PriceFunc
		finish  llm.Event
		missing string
	}{
		{"no price function", nil, llm.Event{Usage: tokens}, usage.MissingPrice},
		{"model without a price", func(string, json.RawMessage, string) (usage.Price, bool) { return usage.Price{}, false }, llm.Event{Usage: tokens}, usage.MissingPrice},
		{"no usage reported", fixedPrice(usage.Price{}), llm.Event{}, usage.MissingTokens},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, s := meterFor(t)
			m.price = c.price
			attemptOn(m, 1)
			m.finish(c.finish)
			if e := onlyEvent(t, s); e.CostUSD != nil || e.Price != nil || e.CostMissing != c.missing {
				t.Fatalf("event %+v, want cost_missing %q", e, c.missing)
			}
		})
	}
}

func TestMeterLeavesARequestThatReachedNoAccountWithoutCostOrReason(t *testing.T) {
	m, s := meterFor(t)
	m.price = fixedPrice(usage.Price{Rates: usage.Rates{Input: 1, Output: 1}})
	m.fail(&llm.Error{Code: llm.CodeRateLimit}, 429)
	if e := onlyEvent(t, s); e.CostUSD != nil || e.Price != nil || e.CostMissing != "" {
		t.Fatalf("event %+v", e)
	}
}

func TestMeterPricesByTheServedModelWhenTheUpstreamOneHasNoPrice(t *testing.T) {
	m, s := meterFor(t)
	var asked []string
	m.price = func(_ string, _ json.RawMessage, model string) (usage.Price, bool) {
		asked = append(asked, model)
		return usage.Price{Model: model, Rates: usage.Rates{Input: 1, Output: 1}}, model == "served"
	}
	attemptOn(m, 1)
	m.response(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Model: "served"}})
	m.finish(llm.Event{Usage: &llm.Usage{InputTokens: i64(1_000_000), OutputTokens: i64(0)}})
	e := onlyEvent(t, s)
	if strings.Join(asked, ",") != "up,served" || e.Price == nil || e.Price.Model != "served" || e.CostUSD == nil || *e.CostUSD != 1 {
		t.Fatalf("asked %v, event %+v", asked, e)
	}
}

func TestMeterRecordsTheFirstOutputOnlyOnce(t *testing.T) {
	m, s := meterFor(t)
	m.start = time.Now().Add(-10 * time.Second)
	attemptOn(m, 1)
	stream := meterStream(&eventStream{events: []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Model: "served"}},
		{Type: llm.EventNative},
		{Type: llm.EventItemStart},
		{Type: llm.EventTextDelta, Delta: "a"},
		{Type: llm.EventTextDelta, Delta: "b"},
	}}, m)
	for range 3 {
		stream.Next()
	}
	if m.ev.TTFTMS != nil {
		t.Fatalf("a time to first token of %d ms before any output", *m.ev.TTFTMS)
	}
	stream.Next()
	first := m.ev.TTFTMS
	if first == nil || *first < 10_000 || *first > 60_000 {
		t.Fatalf("time to first token %v, want about 10000 ms", first)
	}
	m.start = time.Now()
	stream.Next()
	if m.ev.TTFTMS != first || *m.ev.TTFTMS != *first {
		t.Fatalf("time to first token changed to %d ms", *m.ev.TTFTMS)
	}
	m.finish(llm.Event{})
	if e := onlyEvent(t, s); e.TTFTMS == nil || *e.TTFTMS != *first || e.ServedModel != "served" {
		t.Fatalf("event %+v", e)
	}
}

func TestMeterTimesEveryKindOfFirstOutput(t *testing.T) {
	for _, typ := range []string{llm.EventTextDelta, llm.EventReasoningDelta, llm.EventToolInputDelta, llm.EventMedia, llm.EventCandidate} {
		m, _ := meterFor(t)
		m.response(llm.Event{Type: typ})
		if m.ev.TTFTMS == nil {
			t.Errorf("%s did not set the time to first token", typ)
		}
	}
}

func TestMeterDoesNotTimeAnythingButOutput(t *testing.T) {
	for _, ev := range []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Model: "served"}},
		{Type: llm.EventResponseStart},
		{Type: llm.EventNative},
		{Type: llm.EventItemStart},
		{Type: llm.EventItemEnd},
		{Type: llm.EventFinish},
		{Type: llm.EventError},
	} {
		m, _ := meterFor(t)
		m.response(ev)
		if m.ev.TTFTMS != nil {
			t.Errorf("%s set the time to first token", ev.Type)
		}
	}
	m, _ := meterFor(t)
	m.response(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Model: "served"}})
	if m.ev.ServedModel != "served" {
		t.Errorf("served model %q", m.ev.ServedModel)
	}
}

func TestUntimedMeterRecordsNoTimeToFirstToken(t *testing.T) {
	m, s := meterFor(t)
	m.untimed = true
	attemptOn(m, 1)
	m.response(llm.Event{Type: llm.EventTextDelta, Delta: "a"})
	m.finish(llm.Event{})
	if e := onlyEvent(t, s); e.TTFTMS != nil {
		t.Fatalf("event %+v", e)
	}
}

func TestMeterIgnoresOutputAfterTheRecordIsWritten(t *testing.T) {
	m, s := meterFor(t)
	attemptOn(m, 1)
	m.finish(llm.Event{})
	m.response(llm.Event{Type: llm.EventTextDelta, Delta: "a"})
	if m.ev.TTFTMS != nil || onlyEvent(t, s).TTFTMS != nil {
		t.Fatal("a time to first token after the record was written")
	}
}

func TestMeterAveragesTimeToFirstTokenOverTheRecordsThatHaveOne(t *testing.T) {
	m, s := meterFor(t)
	m.ev.TTFTMS = i64(250)
	m.finish(llm.Event{})
	m2 := &meter{store: s, start: time.Now()}
	m2.finish(llm.Event{})
	if sum := s.Summarize(usage.Filter{}, time.Minute, 1); sum.Requests != 2 || sum.AverageTTFTMS != 250 {
		t.Fatalf("totals %+v", sum.Totals)
	}
}

func TestMeterRecordsAPausedProviderAsItsOwnCode(t *testing.T) {
	for _, c := range []struct {
		err  *llm.Error
		want string
	}{
		{&llm.Error{Code: llm.CodeUnavailable, Status: 503, ProviderCode: route.ProviderPaused}, route.ProviderPaused},
		{&llm.Error{Code: llm.CodeUnavailable, Status: 503, ProviderCode: "service_unavailable"}, llm.CodeUnavailable},
	} {
		m, s := meterFor(t)
		m.fail(c.err, 503)
		if got := onlyEvent(t, s).ErrorCode; got != c.want {
			t.Errorf("error_code for provider code %q = %q, want %q", c.err.ProviderCode, got, c.want)
		}
	}
}

func TestChatReplyNotes(t *testing.T) {
	start := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Model: "m1", Format: llm.FormatOpenAIChat}}
	stop := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop, RawReason: "stop"}}
	thinking := []llm.Event{
		{Type: llm.EventItemStart, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
		{Type: llm.EventReasoningDelta, Delta: "private thoughts"},
		{Type: llm.EventItemEnd},
	}
	for _, tc := range []struct {
		name  string
		reply []llm.Event
		want  string
	}{
		{"empty", []llm.Event{stop}, "empty"},
		{"reasoning", append(thinking, stop), "reasoning_only"},
		{"message", append(thinking,
			llm.Event{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			llm.Event{Type: llm.EventTextDelta, Index: 1, Delta: "hi"},
			llm.Event{Type: llm.EventItemEnd, Index: 1}, stop), ""},
		{"tool", []llm.Event{{Type: llm.EventItemStart, Item: &llm.ItemStart{Kind: llm.ItemToolCall, CallID: "call", Name: "fn"}}, {Type: llm.EventItemEnd}, stop}, ""},
		{"opaque", []llm.Event{thinking[0], thinking[1], {Type: llm.EventItemEnd, Opaque: &llm.Opaque{Format: "signature", Data: "private"}}, stop}, ""},
		{"native", []llm.Event{{Type: llm.EventNative, Raw: json.RawMessage(`{"choices":[]}`)}, stop}, ""},
		{"other finish", []llm.Event{{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop, RawReason: "tool_calls"}}}, ""},
		{"candidate", []llm.Event{{Type: llm.EventCandidate, Candidate: &llm.CandidateEvent{Index: 1, Kind: llm.CandidateTextDelta, Delta: "second"}}, stop}, ""},
		{"metadata", []llm.Event{{Type: llm.EventFinish, Finish: stop.Finish, Raw: json.RawMessage(`{"audio":{"id":"audio"}}`)}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newKeepOpenCore(t, 0)
			for _, body := range []string{heldChatBody, heldChatStreamBody} {
				resp, _ := c.reply(t, "/v1/chat/completions", body, []llm.Event{start}, tc.reply)
				ev := c.lastEvent(t)
				b, _ := json.Marshal(ev)
				if resp.StatusCode != 200 || ev.Failed || ev.Attempts != 1 || ev.ReplyNote != tc.want || strings.Contains(string(b), "private") {
					t.Errorf("response %d, event %s, want success with note %q", resp.StatusCode, b, tc.want)
				}
			}
		})
	}
}

func TestChatReplyNotesWithNativeFields(t *testing.T) {
	c := newKeepOpenCore(t, 0)
	for _, tc := range []struct{ extra, content, want string }{
		{`"system_fingerprint":null,"service_tier":"default"`, `"content":null`, "empty"},
		{`"system_fingerprint":"fp_1","service_tier":null`, `"reasoning_content":"hmm"`, "reasoning_only"},
		{`"service_tier":"default","extra":"opaque"`, `"content":null`, ""},
		{`"system_fingerprint":{"extra":true}`, `"content":null`, ""},
	} {
		for _, body := range []string{heldChatBody, heldChatStreamBody} {
			raw := `{"id":"r","model":"m1",` + tc.extra + `,"choices":[{"index":0,"message":{"role":"assistant",` + tc.content + `},"finish_reason":"stop"}]}`
			var reply []llm.Event
			var err error
			if body == heldChatStreamBody {
				d := openaichat.NewStreamDecoder()
				for _, chunk := range []string{strings.Replace(raw, `"message"`, `"delta"`, 1), "[DONE]"} {
					events, err := d.Decode([]byte(chunk))
					if err != nil {
						t.Fatal(err)
					}
					reply = append(reply, events...)
				}
			} else {
				reply, err = openaichat.DecodeResponse([]byte(raw))
				if err != nil {
					t.Fatal(err)
				}
			}
			resp, wire := c.reply(t, "/v1/chat/completions", body, nil, reply)
			ev := c.lastEvent(t)
			if resp.StatusCode != 200 || ev.Failed || ev.ReplyNote != tc.want || !strings.Contains(wire, `"stop"`) {
				t.Errorf("stream %t, fields %s: note %q, want %q, wire %s", ev.Stream, tc.extra, ev.ReplyNote, tc.want, wire)
			}
		}
	}
}
