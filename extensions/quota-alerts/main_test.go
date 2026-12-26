package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/exttest"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk/conformance"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var (
	fetchedAt = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	window1   = time.Date(2026, 12, 1, 14, 5, 0, 0, time.UTC).Unix()
	window2   = time.Date(2026, 12, 1, 19, 5, 0, 0, time.UTC).Unix()
)

type harness struct {
	t        *testing.T
	core     *conformance.Core
	manifest string
	mu       sync.Mutex
	readings []protocol.QuotaReading
	nextID   uint64
	markers  int
	failures int
}

func at(unix int64) string { return strings.TrimPrefix(resetsText(unix, fetchedAt), ", resets ") }

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, core: conformance.NewCore(), manifest: exttest.Local(t)}
	h.core.Answer = h.answer
	return h
}

func (h *harness) answer(method string, _ json.RawMessage) (json.RawMessage, *llm.Error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out any = struct{}{}
	switch method {
	case protocol.HostQuotaGet:
		out = protocol.QuotaReadings{Readings: h.readings}
	case protocol.HostNotify:
		if h.failures > 0 {
			h.failures--
			return nil, &llm.Error{Code: llm.CodeRateLimit, Message: "too many notifications"}
		}
		out = protocol.Notified{ID: fmt.Sprintf("n-%d", len(h.core.CallsOf(protocol.HostNotify)))}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
	}
	return b, nil
}

func (h *harness) holds(readings ...protocol.QuotaReading) {
	h.mu.Lock()
	h.readings = readings
	h.mu.Unlock()
}

func (h *harness) start(settings string) *host.Extension {
	h.t.Helper()
	return h.core.Start(h.t, h.manifest, json.RawMessage(settings))
}

func reading(account, label string, limit protocol.QuotaLimit) protocol.QuotaReading {
	return protocol.QuotaReading{Account: account, Label: label, Provider: "test/alpha", FetchedAt: fetchedAt,
		Quota: &protocol.Quota{Plan: "Pro", Limits: []protocol.QuotaLimit{limit}}}
}

func fiveHour(usedPercent float64, resetsAt int64) protocol.QuotaLimit {
	return protocol.QuotaLimit{ID: "five_hour", Label: "5-hour limit", UsedPercent: &usedPercent, ResetsAt: resetsAt}
}

func (h *harness) send(r protocol.QuotaReading) {
	h.t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		h.t.Fatal(err)
	}
	h.nextID++
	ev := protocol.Event{ID: h.nextID, Type: protocol.EventQuotaUpdated, At: fetchedAt, Data: data}
	if err := h.core.Send(ev); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) notifications() []protocol.Notify {
	var out []protocol.Notify
	for _, c := range h.core.CallsOf(protocol.HostNotify) {
		var n protocol.Notify
		if err := json.Unmarshal(c.Params, &n); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func (h *harness) flush() []protocol.Notify {
	h.t.Helper()
	h.markers++
	account := fmt.Sprintf("marker-%d", h.markers)
	h.send(reading(account, "", fiveHour(95, window1)))
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		all := h.notifications()
		if i := slices.IndexFunc(all, func(n protocol.Notify) bool { return strings.HasPrefix(n.Body, account+":") }); i >= 0 {
			return slices.DeleteFunc(all, func(n protocol.Notify) bool { return strings.HasPrefix(n.Body, "marker-") })
		}
	}
	h.t.Fatal("the program did not handle the marker event")
	return nil
}

func wantNotifications(t *testing.T, got []protocol.Notify, want ...protocol.Notify) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("notifications:\n got %+v\nwant %+v", got, want)
	}
}

var (
	lowAlpha = protocol.Notify{Title: "Running low", Tone: protocol.ToneWarn, Account: "alpha-1", Body: "alpha-1: 15% of the 5-hour limit left, resets " + at(window1) + "."}
	outAlpha = protocol.Notify{Title: "Limit used up", Tone: protocol.ToneBad, Account: "alpha-1", Body: "alpha-1: the 5-hour limit is used up, resets " + at(window1) + "."}
)

func TestNotifiesWhenALimitCrossesTheThresholdAndNotAgainInTheSameWindow(t *testing.T) {
	h := newHarness(t)
	h.start(`{"low_percent":20}`)
	h.send(reading("alpha-1", "", fiveHour(50, window1)))
	h.send(reading("alpha-1", "", fiveHour(79, window1)))
	wantNotifications(t, h.flush())
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	h.send(reading("alpha-1", "", fiveHour(90, window1)))
	wantNotifications(t, h.flush(), lowAlpha)
}

func TestUsedUpAlertsOnceMoreAfterTheLowAlertAndOnceAlone(t *testing.T) {
	h := newHarness(t)
	h.start(`{"low_percent":20}`)
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	h.send(reading("alpha-1", "", fiveHour(100, window1)))
	h.send(reading("alpha-1", "", fiveHour(100, window1)))
	h.send(reading("alpha-1", "", fiveHour(95, window1)))
	wantNotifications(t, h.flush(), lowAlpha, outAlpha)
	h.send(reading("beta", "Work", fiveHour(100, window1)))
	got := h.flush()
	wantNotifications(t, got, lowAlpha, outAlpha, protocol.Notify{Title: "Limit used up", Tone: protocol.ToneBad, Account: "beta", Body: "Work: the 5-hour limit is used up, resets " + at(window1) + "."})
}

func TestANewWindowOrTheLimitRecoveringArmsTheAlertAgain(t *testing.T) {
	h := newHarness(t)
	h.start(`{"low_percent":20}`)
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	h.send(reading("alpha-1", "", fiveHour(85, window2)))
	h.send(reading("alpha-1", "", fiveHour(85, window2)))
	got := h.flush()
	later := lowAlpha
	later.Body = "alpha-1: 15% of the 5-hour limit left, resets " + at(window2) + "."
	wantNotifications(t, got, lowAlpha, later)
	h.send(reading("alpha-1", "", fiveHour(10, window2)))
	h.send(reading("alpha-1", "", fiveHour(85, window2)))
	wantNotifications(t, h.flush(), lowAlpha, later, later)
}

func TestAnAlertIsNotRepeatedAfterARestart(t *testing.T) {
	h := newHarness(t)
	ext := h.start(`{"low_percent":20}`)
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	wantNotifications(t, h.flush(), lowAlpha)
	ext.Stop()
	h.start(`{"low_percent":20}`)
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	wantNotifications(t, h.flush(), lowAlpha)
}

func TestAttachedAppliesTheReadingsTakenWhileTheProgramWasNotRunning(t *testing.T) {
	h := newHarness(t)
	h.holds(reading("alpha-1", "", fiveHour(85, window1)), reading("beta", "Work", fiveHour(10, window1)))
	ext := h.start(`{"low_percent":20}`)
	if _, ok := h.core.WaitCalls(protocol.HostNotify, 1); !ok {
		t.Fatal("no notification for the reading core held at startup")
	}
	wantNotifications(t, h.flush(), lowAlpha)
	ext.Stop()
	h.start(`{"low_percent":20}`)
	wantNotifications(t, h.flush(), lowAlpha)
	if calls := h.core.CallsOf(protocol.HostQuotaGet); len(calls) != 2 {
		t.Errorf("quota.get was called %d times over two starts; want once each", len(calls))
	}
}

func TestLowPercentSettingMovesTheThreshold(t *testing.T) {
	h := newHarness(t)
	h.start(`{"low_percent":50}`)
	h.send(reading("alpha-1", "", fiveHour(45, window1)))
	h.send(reading("beta", "", fiveHour(55, window1)))
	got := h.flush()
	if len(got) != 1 || got[0].Body != "beta: 45% of the 5-hour limit left, resets "+at(window1)+"." {
		t.Fatalf("notifications %+v; want one, for beta, at 45%% left", got)
	}
}

func TestTheThresholdItselfAlerts(t *testing.T) {
	h := newHarness(t)
	h.start(`{"low_percent":20}`)
	h.send(reading("edge", "", fiveHour(79, window1)))
	h.send(reading("edge", "", fiveHour(80, window1)))
	wantNotifications(t, h.flush(), protocol.Notify{Title: "Running low", Tone: protocol.ToneWarn, Account: "edge", Body: "edge: 20% of the 5-hour limit left, resets " + at(window1) + "."})
}

func TestAnAlertCoreRefusedIsTriedAgainOnTheNextReading(t *testing.T) {
	h := newHarness(t)
	h.start(`{"low_percent":20}`)
	h.mu.Lock()
	h.failures = 1
	h.mu.Unlock()
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	if _, ok := h.core.WaitCalls(protocol.HostNotify, 1); !ok {
		t.Fatal("no notify call")
	}
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	h.send(reading("alpha-1", "", fiveHour(85, window1)))
	h.flush()
	var lows int
	for _, n := range h.notifications() {
		if n == lowAlpha {
			lows++
		}
	}
	if lows != 2 {
		t.Fatalf("notify was called %d times for the limit; want 2: the refused one, and one retry that stuck", lows)
	}
}

func TestAmountsInsteadOfAPercentWork(t *testing.T) {
	h := newHarness(t)
	h.start(`{}`)
	used, limit := 45.0, 50.0
	h.send(reading("alpha-1", "", protocol.QuotaLimit{ID: "requests", Used: &used, Limit: &limit, ResetsAt: window1}))
	wantNotifications(t, h.flush(), protocol.Notify{Title: "Running low", Tone: protocol.ToneWarn, Account: "alpha-1", Body: "alpha-1: 10% of the requests left, resets " + at(window1) + "."})
}

func TestConfigureRefusesALowPercentOutOfRange(t *testing.T) {
	for settings, ok := range map[string]bool{`{}`: true, `{"low_percent":1}`: true, `{"low_percent":99}`: true, `{"low_percent":0}`: false, `{"low_percent":100}`: false, `{"low_percent":"x"}`: false} {
		err := (&alerts{}).configure(context.Background(), json.RawMessage(settings))
		if (err == nil) != ok {
			t.Errorf("configure(%s) = %v; want ok = %v", settings, err, ok)
		}
	}
}

func TestMessageNamesTheLabelOrTheIDAndDatesAReset(t *testing.T) {
	r := reading("alpha-1", "", protocol.QuotaLimit{ID: "weekly", ResetsAt: time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC).Unix()})
	if got := message(r, r.Quota.Limits[0], levelLow, 12).Body; got != "alpha-1: 12% of the weekly left, resets "+time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC).Local().Format("2 Jan 15:04 MST")+"." {
		t.Errorf("body = %q", got)
	}
	r.Quota.Limits[0].ResetsAt = 0
	if got := message(r, r.Quota.Limits[0], levelOut, 0).Body; got != "alpha-1: the weekly is used up." {
		t.Errorf("body without a reset = %q", got)
	}
	unlimited := protocol.QuotaLimit{ID: "x", Unlimited: true}
	if _, ok := percentLeft(unlimited); ok {
		t.Error("an unlimited limit has a part left")
	}
}

func TestAUsedUpLimitThatIsBackSaysSoOnce(t *testing.T) {
	h := newHarness(t)
	h.start(`{"low_percent":20}`)
	h.send(reading("alpha-1", "", fiveHour(100, window1)))
	h.send(reading("alpha-1", "", fiveHour(97, window1)))
	h.send(reading("alpha-1", "", fiveHour(0, window2)))
	h.send(reading("alpha-1", "", fiveHour(3, window2)))
	back := protocol.Notify{Title: "Limit back", Tone: protocol.ToneGood, Account: "alpha-1", Body: "alpha-1: the 5-hour limit is back, with 100% left."}
	wantNotifications(t, h.flush(), outAlpha, back)
}

func TestRetryingALowAlertAfterRestartDoesNotRepeatLimitBack(t *testing.T) {
	h := newHarness(t)
	h.core.Answer = func(method string, params json.RawMessage) (json.RawMessage, *llm.Error) {
		if method == protocol.HostNotify && len(h.core.CallsOf(method)) == 3 {
			return nil, &llm.Error{Code: llm.CodeRateLimit, Message: "too many notifications"}
		}
		return h.answer(method, params)
	}
	ext := h.start(`{}`)
	low := reading("alpha-1", "", fiveHour(85, window2))
	back := backMessage(low, low.Quota.Limits[0], 15)
	warn := message(low, low.Quota.Limits[0], levelLow, 15)
	h.send(reading("alpha-1", "", fiveHour(100, window1)))
	h.send(low)
	wantNotifications(t, h.flush(), outAlpha, back, warn)
	ext.Stop()

	h.start(`{}`)
	h.send(low)
	h.send(low)
	wantNotifications(t, h.flush(), outAlpha, back, warn, warn)
}

func TestNotifyBackOffKeepsTheBackNoticeQuiet(t *testing.T) {
	h := newHarness(t)
	h.start(`{"low_percent":20,"notify_back":false}`)
	h.send(reading("alpha-1", "", fiveHour(100, window1)))
	h.send(reading("alpha-1", "", fiveHour(0, window2)))
	wantNotifications(t, h.flush(), outAlpha)
}

func TestRunningLowListsTheLowestFirstAndSaysWhenNothingIs(t *testing.T) {
	readings := []protocol.QuotaReading{
		reading("a", "Work", fiveHour(85, window1)),
		reading("b", "", fiveHour(100, window1)),
		reading("c", "", fiveHour(10, window1)),
	}
	got := lowList(readings, 20)
	if len(got.Items) != 2 {
		t.Fatalf("items %+v; want b then Work", got.Items)
	}
	if b := got.Items[0]; b.Title != "b" || b.Badge != "Used up" || b.Tone != protocol.ToneBad || b.Href != "#/accounts/b" ||
		b.Detail != "The 5-hour limit is used up, resets "+at(window1) {
		t.Errorf("first item %+v", b)
	}
	if w := got.Items[1]; w.Title != "Work" || w.Badge != "15% left" || w.Tone != protocol.ToneWarn ||
		w.Detail != "15% of the 5-hour limit left, resets "+at(window1) {
		t.Errorf("second item %+v", w)
	}
	if err := protocol.CheckPiece(protocol.ShapeList, mustJSON(t, got)); err != nil {
		t.Errorf("the list does not pass the piece check: %v", err)
	}
	none := lowList(readings[2:], 20)
	if len(none.Items) != 1 || none.Items[0].Title != "Nothing is running low" || none.Items[0].Tone != protocol.ToneGood {
		t.Errorf("no low limit gives %+v", none.Items)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
