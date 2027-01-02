package server

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type PriceFunc func(extension string, settings json.RawMessage, model string) (usage.Price, bool)

type meter struct {
	cancelSpend func()
	store       *usage.Store
	started     func(management.RequestStarted)
	finished    func(usage.Event)
	listening   func() bool
	price       PriceFunc
	entered     map[string]usage.Rates
	ev          usage.Event
	start       time.Time
	sent        int
	settings    json.RawMessage
	untimed     bool
	socket      bool
	chatNote    string

	attempts int
	open     bool
	begun    time.Time
	cur      llm.Tried
	tried    []llm.Tried
	done     bool
	running  *running
}

func (g *Generation) newMeter(r *http.Request, start time.Time, req llm.Request, key string) *meter {
	told := g.Finished != nil && g.Listening != nil && g.Listening()
	if g.Usage == nil && !told {
		return nil
	}
	m := &meter{store: g.Usage, start: start, price: g.Price}
	if g.Config != nil {
		m.entered = g.Config.Models.Prices
	}
	if g.Finished != nil && g.Listening != nil {
		m.started, m.finished, m.listening = g.Started, g.Finished, g.Listening
	}
	m.ev = usage.Event{ServiceTier: req.Options.ServiceTier, Timestamp: start.UTC(), Endpoint: r.URL.Path, Stream: req.Stream, Model: askedModel(req)}
	if t := traceOf(r); t != nil {
		m.running, m.ev.ID = t.running, t.id
	}
	if m.running != nil {
		m.ev.KeyID, m.ev.HomeKey = m.running.keyID, m.running.homeKey
		m.ev.LinkGeneration = m.running.linkGen
	} else {
		m.ev.KeyID, m.ev.HomeKey = g.usageKeys(key)
	}
	if m.ev.KeyID != "" {
		m.ev.Label = g.Config.KeyLabel(m.ev.KeyID)
	}
	if a := ClientIP(r); a.IsValid() {
		m.ev.ClientIP = a.String()
	}
	return m
}

func (g *Generation) startMeter(r *http.Request, start time.Time, req llm.Request, key string) *meter {
	m := g.newMeter(r, start, req, key)
	m.announce()
	return m
}

func (m *meter) announce() {
	if m == nil || m.started == nil || !m.listening() {
		return
	}
	m.started(management.RequestStarted{ID: m.ev.ID, StartedAt: m.ev.Timestamp, Endpoint: m.ev.Endpoint, Stream: m.ev.Stream,
		Model: m.ev.Model, KeyID: m.ev.KeyID, Label: m.ev.Label})
}

func (g *Generation) usageKeys(key string) (string, *usage.Key) {
	shared, ok := g.Config.sharedClientKey(key)
	if ok && !g.Config.matches(key, g.Config.clientKeyDigests()) {
		return shared.ID, nil
	}
	if len(g.Config.ClientKeys) == 0 || key == "" || g.KeyID == nil {
		return "", nil
	}
	id := g.KeyID(key)
	if ok {
		return id, &usage.Key{ID: shared.ID, Label: shared.Label}
	}
	return id, nil
}

func (m *meter) response(ev llm.Event) {
	if m == nil || m.done {
		return
	}
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		m.ev.NoteResponse(ev.Response)
		if ev.Response.Model != "" {
			m.ev.ServedModel = ev.Response.Model
		}
		return
	}
	if m.ev.TTFTMS == nil && !m.untimed && usage.FirstOutput(ev.Type) {
		ms := time.Since(m.start).Milliseconds()
		m.ev.TTFTMS = &ms
	}
}

func (m *meter) attempt(a route.Attempt, trace string) {
	if m == nil {
		return
	}
	m.ev.ID, m.ev.Provider, m.ev.Account, m.ev.AccountName, m.ev.ChainStep, m.ev.Why = trace, a.Extension, a.Account, a.Name, a.Step, a.Why
	m.ev.ChainModel = a.ChainModel
	m.ev.PublicID, m.ev.AccountKind, m.settings = a.Public, a.Kind, a.Settings
	m.cancelSpend = a.CancelSpend
	m.ev.SpendID = a.SpendID
	m.ev.PaidExtra = a.PaidExtra
	m.ev.UpstreamModel = ""
	if a.Model != m.ev.Model {
		m.ev.UpstreamModel = a.Model
	}
	m.attempts++
	m.open, m.begun, m.cur = true, time.Now(), llm.Tried{Account: a.Public, Provider: a.Extension, Model: a.Model}
}

const maxTried = 16

func (m *meter) attemptFailed(t llm.Tried) {
	if m == nil {
		return
	}
	m.open = false
	m.addTried(usage.TimedAttempt(t, m.start, m.begun))
}

func (m *meter) addTried(t llm.Tried) {
	if len(m.tried) < maxTried {
		m.tried = append(m.tried, t)
		return
	}
	m.tried[maxTried-1] = t
}

func chatMetadataOnly(raw []byte) bool {
	if len(raw) == 0 {
		return true
	}
	if len(raw) > 1<<10 {
		return false
	}
	var space [2]jsonscan.Member
	fields, ok := jsonscan.AppendObject(space[:0], raw)
	if !ok || len(fields) > len(space) {
		return false
	}
	for _, f := range fields {
		if string(f.Key) != `"system_fingerprint"` && string(f.Key) != `"service_tier"` {
			return false
		}
		if !jsonscan.IsString(f.Value) && !jsonscan.IsNull(f.Value) {
			return false
		}
	}
	return true
}

func (m *meter) chatOutput(ev *llm.Event) {
	if m == nil || m.chatNote == "" {
		return
	}
	if len(ev.Raw) != 0 || ev.Opaque != nil || len(ev.Citations) != 0 {
		m.chatNote = ""
		return
	}
	switch ev.Type {
	case llm.EventResponseStart, llm.EventItemEnd:
		return
	case llm.EventItemStart:
		if ev.Item != nil && (ev.Item.Kind == llm.ItemMessage || ev.Item.Kind == llm.ItemReasoning) {
			return
		}
	case llm.EventReasoningDelta:
		if ev.Delta != "" {
			m.chatNote = usage.ReplyReasoningOnly
		}
		return
	case llm.EventTextDelta:
		if ev.Delta == "" {
			return
		}
	case llm.EventFinish:
		if ev.Finish != nil && ev.Finish.Reason == llm.FinishStop && ev.Finish.RawReason == "stop" &&
			len(ev.Sources) == 0 && len(ev.SearchQueries) == 0 && len(ev.CodeExecutions) == 0 {
			return
		}
	}
	m.chatNote = ""
}

func (m *meter) finish(ev llm.Event) {
	if m == nil || m.done {
		return
	}
	e := m.event(cmp.Or(m.sent, http.StatusOK), "ok")
	e.ReplyNote = m.chatNote
	e.Tokens, e.Reported = usage.TokensOf(ev.Usage), usage.ReportedCost(ev.Usage)
	e.NoteCharges(ev.Usage, ev.Raw)
	m.record(e)
}

func (m *meter) fail(e *llm.Error, status int) {
	if m == nil || m.done {
		return
	}
	if e.Code == llm.CodeCancelled && !m.running.byOperator() {
		status = m.sent
	}
	ev := m.event(status, route.ResultCode(e))
	ev.NoteCharges(e.Usage, nil)
	ev.Failed, ev.ErrorCode, ev.Tokens, ev.Reported = true, route.UsageCode(e), usage.TokensOf(e.Usage), usage.ReportedCost(e.Usage)
	if e.Routed != nil {
		ev.LeftOut = leftOut(e.Routed.LeftOut)
	}
	if ev.Provider == "" {
		ev.Provider = e.Paused
	}
	ev.PinnedAccount = e.PinnedAccount
	ev.Error = usage.ErrorText(e.Message)
	ev.RetryAt = m.retryAt(e, status, time.Now())
	m.record(ev)
}

func (m *meter) retryAt(e *llm.Error, status int, now time.Time) *time.Time {
	return RetryAt(e, status, m.socket, now)
}

func RetryAt(e *llm.Error, status int, socket bool, now time.Time) *time.Time {
	var at time.Time
	until, retryable := route.RetryableUntil(e)
	switch {
	case e.UsageLimit != nil:
		at = e.UsageLimit.ResetsAt.UTC().Truncate(time.Second)
	case retryable:
		at = now.Add(llm.WholeSeconds(min(until.Sub(now), sdk.MaxRetryAfter)) + time.Second - 1).UTC().Truncate(time.Second)
	case route.WaitCannotHelp(e):
		return nil
	case socket && e.QuotaResetsAt.IsZero():
		return nil
	case !socket && status != http.StatusTooManyRequests && status != http.StatusServiceUnavailable && status != 529:
		return nil
	case e.RetryAfterMS > 0:
		wait := sdk.MaxRetryAfter
		if e.RetryAfterMS < wait.Milliseconds() {
			wait = time.Duration(e.RetryAfterMS) * time.Millisecond
		}
		at = now.Add(llm.WholeSeconds(wait) + time.Second - 1).UTC().Truncate(time.Second)
	}
	if at.IsZero() {
		return nil
	}
	return &at
}

func (m *meter) record(e usage.Event) {
	m.priced(&e)
	if m.store != nil {
		e.Seq = m.store.Add(e)
		m.store.Flush()
	}
	if m.finished != nil && m.listening() {
		m.finished(e)
	}
}

const maxLeftOut = 8

func leftOut(l []llm.LeftOut) []llm.LeftOut {
	if len(l) == 0 {
		return nil
	}
	out := slices.Clone(l[:min(len(l), maxLeftOut)])
	for i := range out {
		out[i].ID = ""
	}
	return out
}

func (m *meter) drop() {
	if m != nil && !m.done {
		if m.cancelSpend != nil {
			m.cancelSpend()
		}
		m.done = true
	}
}

func (m *meter) event(status int, result string) usage.Event {
	m.done = true
	e := m.ev
	e.Attempts = m.attempts
	if m.open {
		m.cur.Result = result
		if result != "ok" || m.attempts > 1 {
			m.addTried(usage.TimedAttempt(m.cur, m.start, m.begun))
		}
	}
	e.Tried = m.tried
	e.LatencyMS = time.Since(m.start).Milliseconds()
	e.Status = status
	return e
}

func (m *meter) priced(e *usage.Event) {
	var find func(string) (usage.Price, bool)
	if m.price != nil {
		find = func(model string) (usage.Price, bool) { return m.price(e.Provider, m.settings, model) }
	}
	e.PriceWith(find, m.entered)
}

type metered struct {
	Stream
	m *meter
}

func (s metered) Next() llm.Event {
	ev := s.Stream.Next()
	s.m.response(ev)
	return ev
}

func (s metered) Close() {
	s.Stream.Close()
	s.m.fail(&llm.Error{Code: llm.CodeCancelled}, s.m.sent)
}

func meterStream(stream Stream, m *meter) Stream {
	if m == nil {
		return stream
	}
	return metered{stream, m}
}
