package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const stepWait = 5 * time.Second

type coreConn struct {
	t      *testing.T
	conn   interface{ Close() error }
	frames chan protocol.AttachFrame
	send   func(protocol.AttachFrame)
}

func openCore(t *testing.T, ext Extension) *coreConn {
	t.Helper()
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	t.Cleanup(func() { conn.Close() })
	call := protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpAttach, Settings: json.RawMessage(`{}`)}
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}
	c := &coreConn{t: t, conn: conn, frames: make(chan protocol.AttachFrame, 4096)}
	var wmu sync.Mutex
	c.send = func(f protocol.AttachFrame) {
		wmu.Lock()
		defer wmu.Unlock()
		if err := protocol.WriteFrame(conn, f); err != nil {
			t.Errorf("writing a %s frame: %v", f.Type, err)
		}
	}
	frames := protocol.NewFrameReader(conn)
	go func() {
		defer close(c.frames)
		for {
			var f protocol.AttachFrame
			if err := frames.Read(&f); err != nil {
				return
			}
			c.frames <- f
		}
	}()
	return c
}

func attachCore(t *testing.T, ext Extension) (*coreConn, protocol.AttachFrame) {
	t.Helper()
	c := openCore(t, ext)
	return c, c.next()
}

func (c *coreConn) next() protocol.AttachFrame {
	c.t.Helper()
	select {
	case f, ok := <-c.frames:
		if !ok {
			c.t.Fatal("the connection closed")
		}
		return f
	case <-time.After(stepWait):
		c.t.Fatal("no frame from the extension")
		return protocol.AttachFrame{}
	}
}

func (c *coreConn) nextHost() protocol.AttachFrame {
	c.t.Helper()
	f := c.next()
	if f.Type != protocol.TypeHost {
		c.t.Fatalf("frame %+v; want a host call", f)
	}
	return f
}

func (c *coreConn) answer(id string, result any, err *llm.Error) {
	f := protocol.AttachFrame{Type: protocol.TypeHostResult, ID: id, Error: err}
	if result != nil {
		b, merr := json.Marshal(result)
		if merr != nil {
			c.t.Fatal(merr)
		}
		f.Result = b
	}
	c.send(f)
}

func (c *coreConn) event(id uint64, typ string) {
	c.send(protocol.AttachFrame{Type: protocol.TypeEvent, ID: "c-" + strconv.FormatUint(id, 10), Event: &protocol.Event{ID: id, Type: typ, At: time.Now().UTC()}})
}

type hostRecorder struct {
	attached chan *Host
	ctxs     chan context.Context
}

func newHostRecorder() *hostRecorder {
	return &hostRecorder{attached: make(chan *Host, 1), ctxs: make(chan context.Context, 1)}
}

func (r *hostRecorder) attach(ctx context.Context, h *Host) {
	r.ctxs <- ctx
	r.attached <- h
}

func (r *hostRecorder) host(t *testing.T) (*Host, context.Context) {
	t.Helper()
	select {
	case h := <-r.attached:
		return h, <-r.ctxs
	case <-time.After(stepWait):
		t.Fatal("Attached was not called")
		return nil, nil
	}
}

func listenerExt(r *hostRecorder, events func(context.Context, protocol.Event)) Extension {
	return Extension{ID: "test/sdk", Version: "0.0.0", Attached: r.attach, Events: events}
}

func TestExtensionsListAttachForEventsAndAttached(t *testing.T) {
	noop := func(context.Context, protocol.Event) {}
	for name, ext := range map[string]Extension{
		"Events":    {Events: noop},
		"Attached":  {Attached: func(context.Context, *Host) {}},
		"Configure": {Configure: func(context.Context, json.RawMessage) error { return nil }},
	} {
		if ops := ext.operations(); !containsString(ops, protocol.OpAttach) {
			t.Errorf("with %s set, operations = %v; want attach", name, ops)
		}
	}
	if ops := (Extension{}).operations(); containsString(ops, protocol.OpAttach) {
		t.Errorf("with none of Configure, Events and Attached set, operations = %v; want no attach", ops)
	}
	if protocol.Minor < protocol.HostMinor {
		t.Errorf("protocol.Minor = %d, below %d, which events and host calls need", protocol.Minor, protocol.HostMinor)
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestAttachReadyComesAtOnceWithoutConfigure(t *testing.T) {
	r := newHostRecorder()
	_, reply := attachCore(t, listenerExt(r, nil))
	if reply.Type != protocol.TypeAttachReady {
		t.Fatalf("attach reply %+v; want attach.ready", reply)
	}
	if h, _ := r.host(t); h == nil {
		t.Fatal("Attached got a nil Host")
	}
}

func TestAttachedRunsOnceAfterReadyAndItsContextEndsWithTheConnection(t *testing.T) {
	r := newHostRecorder()
	core, reply := attachCore(t, listenerExt(r, nil))
	if reply.Type != protocol.TypeAttachReady {
		t.Fatalf("attach reply %+v", reply)
	}
	h, ctx := r.host(t)
	if HostFrom(ctx) != h {
		t.Error("HostFrom(ctx) is not the Host Attached got")
	}
	select {
	case <-r.attached:
		t.Fatal("Attached ran twice")
	case <-time.After(50 * time.Millisecond):
	}
	core.conn.Close()
	select {
	case <-ctx.Done():
	case <-time.After(stepWait):
		t.Fatal("Attached's context did not end when the connection closed")
	}
	_, err := h.Notify(context.Background(), protocol.Notify{Title: "late"})
	var le *llm.Error
	if !errors.As(err, &le) || le.Code != llm.CodeUnavailable {
		t.Errorf("a call after the connection closed returned %v; want code unavailable", err)
	}
}

func TestHostCallsBeforeReadyFailAtOnceAndSendNothing(t *testing.T) {
	got := make(chan error, 1)
	release := make(chan struct{})
	ext := Extension{ID: "test/sdk", Version: "0.0.0", Configure: func(ctx context.Context, _ json.RawMessage) error {
		_, err := HostFrom(ctx).Notify(ctx, protocol.Notify{Title: "too early"})
		got <- err
		<-release
		return nil
	}}
	core := openCore(t, ext)
	select {
	case err := <-got:
		var le *llm.Error
		if !errors.As(err, &le) || le.Code != llm.CodeUnavailable {
			t.Fatalf("a call before attach.ready returned %v; want code unavailable", err)
		}
	case <-time.After(stepWait):
		t.Fatal("the call before attach.ready did not return")
	}
	close(release)
	if f := core.next(); f.Type != protocol.TypeAttachReady {
		t.Fatalf("first frame %+v; want attach.ready, with no host frame before it", f)
	}
}

func TestTypedHostMethods(t *testing.T) {
	r := newHostRecorder()
	core, _ := attachCore(t, listenerExt(r, nil))
	h, _ := r.host(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	failed := true
	cases := []struct {
		name   string
		method string
		params string
		result any
		call   func() (any, error)
		want   string
	}{
		{"StateGet", protocol.HostStateGet, `{"key":"k"}`, protocol.StateValue{Found: true, Value: json.RawMessage(`{"n":1}`)},
			func() (any, error) { v, found, err := h.StateGet(ctx, "k"); return []any{string(v), found}, err }, `["{\"n\":1}",true]`},
		{"StatePut", protocol.HostStatePut, `{"key":"k","value":{"n":2}}`, struct{}{},
			func() (any, error) { return nil, h.StatePut(ctx, "k", map[string]int{"n": 2}) }, `null`},
		{"StateDelete", protocol.HostStateDelete, `{"key":"k"}`, protocol.StateFound{Found: true},
			func() (any, error) { return h.StateDelete(ctx, "k") }, `true`},
		{"StateList", protocol.HostStateList, `{"prefix":"p/"}`, protocol.StateKeys{Keys: []string{"p/a", "p/b"}},
			func() (any, error) { return h.StateList(ctx, "p/") }, `["p/a","p/b"]`},
		{"Accounts", protocol.HostAccountsList, `{"provider":"test/alpha"}`, protocol.HostAccounts{Accounts: []protocol.HostAccount{{ID: "alpha-1", State: "active"}}},
			func() (any, error) { return h.Accounts(ctx, "test/alpha") }, `[{"id":"alpha-1","state":"active"}]`},
		{"Quota", protocol.HostQuotaGet, `{"account":"alpha-1"}`, protocol.QuotaReadings{Readings: []protocol.QuotaReading{{Account: "alpha-1", FetchedAt: at, Quota: &protocol.Quota{Plan: "Pro"}}}},
			func() (any, error) { return h.Quota(ctx, "alpha-1") }, `[{"account":"alpha-1","fetched_at":"2026-12-01T09:30:00Z","quota":{"plan":"Pro","limits":null}}]`},
		{"RefreshQuota", protocol.HostQuotaRefresh, `{"account":"alpha-1"}`, protocol.QuotaReading{Account: "alpha-1", Provider: "test/alpha", FetchedAt: at, Quota: &protocol.Quota{Plan: "Pro"}},
			func() (any, error) { return h.RefreshQuota(ctx, "alpha-1") }, `{"account":"alpha-1","provider":"test/alpha","fetched_at":"2026-12-01T09:30:00Z","quota":{"plan":"Pro","limits":null}}`},
		{"AccountModels", protocol.HostAccountsModels, `{"account":"alpha-1"}`, protocol.AccountModels{Models: []protocol.AccountModel{{Model: protocol.Model{ID: "m-1"}, Names: []string{"m-1", "alpha/m-1"}}, {Model: protocol.Model{ID: "m-2"}, Names: []string{}, Excluded: true}}},
			func() (any, error) { return h.AccountModels(ctx, "alpha-1") }, `[{"id":"m-1","names":["m-1","alpha/m-1"]},{"id":"m-2","names":[],"excluded":true}]`},
		{"Usage", protocol.HostUsageQuery, `{"failed":true,"limit":5}`, protocol.UsagePage{Next: 9, More: true},
			func() (any, error) { return h.Usage(ctx, protocol.UsageQuery{Failed: &failed, Limit: 5}) }, `{"events":null,"next":9,"more":true}`},
		{"Notify", protocol.HostNotify, `{"title":"Running low","body":"b","tone":"warn","account":"alpha-1"}`, protocol.Notified{ID: "n-3"},
			func() (any, error) {
				return h.Notify(ctx, protocol.Notify{Title: "Running low", Body: "b", Tone: protocol.ToneWarn, Account: "alpha-1"})
			}, `"n-3"`},
		{"Generate", protocol.HostGenerate, `{"request":{"model":"m","stream":false,"items":null,"options":{}},"account":"alpha-1"}`, protocol.Generated{Account: "alpha-1", Text: "hi"},
			func() (any, error) {
				g, err := h.Generate(ctx, protocol.GenerateCall{Request: llm.Request{Model: "m"}, Account: "alpha-1"})
				return g.Text, err
			}, `"hi"`},
		{"ResetRouting", protocol.HostRoutingReset, `{"account":"alpha-1"}`, protocol.RoutingReset{Cleared: 2},
			func() (any, error) { return h.ResetRouting(ctx, "alpha-1") }, `2`},
		{"Emit", protocol.HostEventsEmit, `{"event":"running_low","data":{"a":1}}`, struct{}{},
			func() (any, error) { return nil, h.Emit(ctx, "running_low", map[string]int{"a": 1}) }, `null`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			type outcome struct {
				v   any
				err error
			}
			done := make(chan outcome, 1)
			go func() {
				v, err := tc.call()
				done <- outcome{v, err}
			}()
			f := core.nextHost()
			if f.Method != tc.method || compactJSON(f.Params) != compactJSON([]byte(tc.params)) || f.ID == "" || len(f.ID) > protocol.MaxHostCallID {
				t.Fatalf("host frame %s %s id %q; want %s %s", f.Method, f.Params, f.ID, tc.method, tc.params)
			}
			core.answer(f.ID, tc.result, nil)
			select {
			case o := <-done:
				if o.err != nil {
					t.Fatal(o.err)
				}
				got, _ := json.Marshal(o.v)
				if compactJSON(got) != compactJSON([]byte(tc.want)) {
					t.Errorf("returned %s; want %s", got, tc.want)
				}
			case <-time.After(stepWait):
				t.Fatal("the call did not return")
			}
		})
	}
}

func compactJSON(b []byte) string {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return string(b)
	}
	out, _ := json.Marshal(v)
	return string(out)
}

func TestHostErrorsComeBackAsLLMErrors(t *testing.T) {
	r := newHostRecorder()
	core, _ := attachCore(t, listenerExt(r, nil))
	h, _ := r.host(t)
	done := make(chan error, 1)
	go func() {
		_, err := h.Usage(context.Background(), protocol.UsageQuery{})
		done <- err
	}()
	f := core.nextHost()
	core.answer(f.ID, nil, &llm.Error{Code: protocol.CodePermissionDenied, Message: "test/sdk did not list the permission usage.read"})
	var le *llm.Error
	if err := <-done; !errors.As(err, &le) || le.Code != protocol.CodePermissionDenied || !strings.Contains(le.Message, "usage.read") {
		t.Fatalf("the call returned %v; want an *llm.Error with code permission_denied", err)
	}
}

func TestConcurrentHostCallsGetUniqueIDsAndTheirOwnResults(t *testing.T) {
	r := newHostRecorder()
	core, _ := attachCore(t, listenerExt(r, nil))
	h, _ := r.host(t)
	const n = 40
	var wg sync.WaitGroup
	got := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := h.Notify(context.Background(), protocol.Notify{Title: strconv.Itoa(i)})
			if err != nil {
				t.Errorf("call %d: %v", i, err)
			}
			got[i] = id
		}()
	}
	var frames []protocol.AttachFrame
	ids := map[string]bool{}
	for range n {
		f := core.nextHost()
		if ids[f.ID] {
			t.Fatalf("id %q used by two calls waiting at once", f.ID)
		}
		ids[f.ID] = true
		frames = append(frames, f)
	}
	for i := len(frames) - 1; i >= 0; i-- {
		var p protocol.Notify
		if err := json.Unmarshal(frames[i].Params, &p); err != nil {
			t.Fatal(err)
		}
		core.answer(frames[i].ID, protocol.Notified{ID: "n-" + p.Title}, nil)
	}
	wg.Wait()
	for i, id := range got {
		if id != "n-"+strconv.Itoa(i) {
			t.Errorf("call %d got result %q; want n-%d: each call gets the result with its id", i, id, i)
		}
	}
}

func TestHostCallContextEndAbandonsTheWaitAndDropsTheLateResult(t *testing.T) {
	r := newHostRecorder()
	core, _ := attachCore(t, listenerExt(r, nil))
	h, _ := r.host(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.Notify(ctx, protocol.Notify{Title: "a"})
		done <- err
	}()
	first := core.nextHost()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled call returned %v; want context.Canceled", err)
	}
	h.mu.Lock()
	waiting := len(h.waiting)
	h.mu.Unlock()
	if waiting != 0 {
		t.Errorf("%d calls still wait after the only call's context ended", waiting)
	}
	core.answer(first.ID, protocol.Notified{ID: "late"}, nil)
	next := make(chan string, 1)
	go func() {
		id, _ := h.Notify(context.Background(), protocol.Notify{Title: "b"})
		next <- id
	}()
	second := core.nextHost()
	core.answer(second.ID, protocol.Notified{ID: "n-2"}, nil)
	if id := <-next; id != "n-2" {
		t.Errorf("the next call got %q; want its own result n-2", id)
	}
}

func TestPendingHostCallFailsWhenTheConnectionCloses(t *testing.T) {
	r := newHostRecorder()
	core, _ := attachCore(t, listenerExt(r, nil))
	h, _ := r.host(t)
	done := make(chan error, 1)
	go func() {
		_, err := h.Notify(context.Background(), protocol.Notify{Title: "a"})
		done <- err
	}()
	core.nextHost()
	core.conn.Close()
	select {
	case err := <-done:
		var le *llm.Error
		if !errors.As(err, &le) || le.Code != llm.CodeUnavailable {
			t.Fatalf("a waiting call returned %v after the connection closed; want code unavailable", err)
		}
	case <-time.After(stepWait):
		t.Fatal("a waiting call did not return when the connection closed")
	}
}

func TestNilHostCallsFailUnavailable(t *testing.T) {
	var h *Host
	var le *llm.Error
	if _, err := h.Notify(context.Background(), protocol.Notify{Title: "x"}); !errors.As(err, &le) || le.Code != llm.CodeUnavailable {
		t.Errorf("a nil Host's call returned %v; want code unavailable", err)
	}
	if got := HostFrom(context.Background()); got != nil {
		t.Errorf("HostFrom(ctx without a host) = %v; want nil", got)
	}
}

type eventLog struct {
	mu   sync.Mutex
	got  []protocol.Event
	seen chan struct{}
}

func newEventLog() *eventLog { return &eventLog{seen: make(chan struct{}, 8192)} }

func (l *eventLog) handle(_ context.Context, ev protocol.Event) {
	l.mu.Lock()
	l.got = append(l.got, ev)
	l.mu.Unlock()
	l.seen <- struct{}{}
}

func (l *eventLog) wait(t *testing.T, n int) []protocol.Event {
	t.Helper()
	deadline := time.After(stepWait)
	for {
		l.mu.Lock()
		got := append([]protocol.Event(nil), l.got...)
		l.mu.Unlock()
		if len(got) >= n {
			return got
		}
		select {
		case <-l.seen:
		case <-deadline:
			t.Fatalf("Events got %d events; want %d", len(got), n)
		}
	}
}

func TestEventsAreDeliveredInOrderAndUnknownFramesAreSkipped(t *testing.T) {
	l := newEventLog()
	core, reply := attachCore(t, Extension{ID: "test/sdk", Version: "0.0.0", Events: l.handle})
	if reply.Type != protocol.TypeAttachReady {
		t.Fatalf("attach reply %+v", reply)
	}
	for i := uint64(1); i <= 20; i++ {
		core.event(i, protocol.EventQuotaUpdated)
		if i == 5 {
			core.send(protocol.AttachFrame{Type: "future.frame", ID: "c-future"})
		}
	}
	got := l.wait(t, 20)
	for i, ev := range got {
		if ev.ID != uint64(i+1) || ev.Type != protocol.EventQuotaUpdated {
			t.Fatalf("event %d is %+v; want id %d, in the order core sent them", i, ev, i+1)
		}
	}
	if len(got) != 20 {
		t.Errorf("Events got %d events; want 20", len(got))
	}
}

func TestAHandlerWaitingOnAHostCallDoesNotStopTheConnectionFromReading(t *testing.T) {
	l := newEventLog()
	var first sync.Once
	ext := Extension{ID: "test/sdk", Version: "0.0.0", Events: func(ctx context.Context, ev protocol.Event) {
		first.Do(func() { _, _ = HostFrom(ctx).Notify(ctx, protocol.Notify{Title: "waits"}) })
		l.handle(ctx, ev)
	}}
	core, _ := attachCore(t, ext)
	core.event(1, protocol.EventQuotaUpdated)
	call := core.nextHost()
	for i := uint64(2); i <= 50; i++ {
		core.event(i, protocol.EventQuotaUpdated)
	}
	time.Sleep(50 * time.Millisecond)
	core.answer(call.ID, protocol.Notified{ID: "n-1"}, nil)
	got := l.wait(t, 50)
	for i, ev := range got {
		if ev.ID != uint64(i+1) {
			t.Fatalf("event %d is %d; want the order core sent them", i, ev.ID)
		}
	}
}

func TestEventsPastTheQueueAreDroppedAndCountedInTheNextEventsLost(t *testing.T) {
	l := newEventLog()
	entered, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	ext := Extension{ID: "test/sdk", Version: "0.0.0", Events: func(ctx context.Context, ev protocol.Event) {
		first.Do(func() {
			close(entered)
			<-release
		})
		l.handle(ctx, ev)
	}}
	core, _ := attachCore(t, ext)
	core.event(1, protocol.EventQuotaUpdated)
	<-entered
	const sent, extra = 1 + maxQueuedEvents, 7
	for i := uint64(2); i <= sent+extra; i++ {
		core.event(i, protocol.EventQuotaUpdated)
	}
	time.Sleep(200 * time.Millisecond)
	close(release)
	l.wait(t, sent)
	time.Sleep(100 * time.Millisecond)
	core.event(sent+extra+1, protocol.EventQuotaUpdated)
	got := l.wait(t, sent+1)
	var lost uint64
	for i, ev := range got {
		lost += ev.Lost
		if ev.Lost != 0 && i != len(got)-1 {
			t.Errorf("event %d carries lost = %d; only the first event after the drop may", ev.ID, ev.Lost)
		}
	}
	if len(got) != sent+1 || lost != extra || got[len(got)-1].Lost != extra {
		t.Errorf("Events got %d events with %d lost, the last carrying %d; want %d events and %d lost on the last", len(got), lost, got[len(got)-1].Lost, sent+1, extra)
	}
}

func TestAPanickingEventsHandlerIsLoggedAndTheNextEventIsDelivered(t *testing.T) {
	var log lockedBuffer
	configureLogMu.Lock()
	old := configureLog
	configureLog = &log
	configureLogMu.Unlock()
	t.Cleanup(func() {
		configureLogMu.Lock()
		configureLog = old
		configureLogMu.Unlock()
	})
	l := newEventLog()
	ext := Extension{ID: "test/sdk", Version: "0.0.0", Events: func(ctx context.Context, ev protocol.Event) {
		if ev.ID == 1 {
			panic("boom")
		}
		l.handle(ctx, ev)
	}}
	core, _ := attachCore(t, ext)
	core.event(1, protocol.EventQuotaUpdated)
	core.event(2, protocol.EventQuotaUpdated)
	if got := l.wait(t, 1); got[0].ID != 2 {
		t.Fatalf("Events got %+v after a panic; want event 2", got)
	}
	if !strings.Contains(log.String(), "events: the extension panicked: boom") {
		t.Errorf("log %q lacks the panic", log.String())
	}
}

func TestEventsWithoutAnEventsHandlerAreIgnored(t *testing.T) {
	r := newHostRecorder()
	core, _ := attachCore(t, Extension{ID: "test/sdk", Version: "0.0.0", Attached: r.attach})
	h, _ := r.host(t)
	core.event(1, protocol.EventQuotaUpdated)
	done := make(chan error, 1)
	go func() {
		_, err := h.Notify(context.Background(), protocol.Notify{Title: "a"})
		done <- err
	}()
	core.answer(core.nextHost().ID, protocol.Notified{ID: "n"}, nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestACallRightAfterTheReadyFrameIsReadIsNotRefused(t *testing.T) {
	for range 2000 {
		core, side := net.Pipe()
		h := newHost(side)
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		go func() {
			var f protocol.AttachFrame
			if err := protocol.ReadFrame(core, &f); err != nil || f.Type != protocol.TypeAttachReady {
				result <- fmt.Errorf("read %+v, %v; want attach.ready", f, err)
				return
			}
			call := make(chan error, 1)
			go func() { call <- h.Call(ctx, protocol.HostNotify, nil, nil) }()
			frame := make(chan error, 1)
			go func() {
				var hf protocol.AttachFrame
				frame <- protocol.ReadFrame(core, &hf)
			}()
			select {
			case err := <-call:
				result <- fmt.Errorf("the call returned %v without sending a frame", err)
			case err := <-frame:
				result <- err
			}
		}()
		if err := h.markReady(); err != nil {
			t.Fatal(err)
		}
		err := <-result
		cancel()
		core.Close()
		side.Close()
		if err != nil {
			t.Fatalf("a call made as soon as attach.ready was read: %v", err)
		}
	}
}

func TestADroppedEventsOwnLostCountCarriesOver(t *testing.T) {
	q := &eventQueue{wake: make(chan struct{}, 1)}
	for i := range maxQueuedEvents {
		q.put(protocol.Event{ID: uint64(i + 1)})
	}
	q.put(protocol.Event{ID: maxQueuedEvents + 1, Lost: 5})
	if _, ok := q.take(); !ok {
		t.Fatal("the queue is empty")
	}
	q.put(protocol.Event{ID: maxQueuedEvents + 2})
	var last protocol.Event
	for ev, ok := q.take(); ok; ev, ok = q.take() {
		last = ev
	}
	if last.ID != maxQueuedEvents+2 || last.Lost != 6 {
		t.Errorf("the event after a dropped one that reported 5 lost: %+v, want lost 6", last)
	}
}

func TestWalkUsageKeepsFiltersAndStopsAtAStuckCursor(t *testing.T) {
	r := newHostRecorder()
	core, _ := attachCore(t, listenerExt(r, nil))
	h, _ := r.host(t)
	done := make(chan error, 1)
	var got []uint64
	go func() {
		done <- h.WalkUsage(t.Context(), protocol.UsageQuery{Account: "a", Limit: 1}, func(e protocol.UsageRecord) { got = append(got, e.Seq) })
	}()
	for _, after := range []uint64{0, 5} {
		f := core.nextHost()
		var q protocol.UsageQuery
		if json.Unmarshal(f.Params, &q) != nil || q.After != after || q.Account != "a" || q.Limit != 1 {
			t.Fatal(string(f.Params))
		}
		page := protocol.UsagePage{Next: 5, More: true}
		if after == 0 {
			page.Events = []protocol.UsageRecord{{Seq: 5}}
		}
		core.answer(f.ID, page, nil)
	}
	select {
	case err := <-done:
		if err == nil || len(got) != 1 || got[0] != 5 {
			t.Fatalf("%v: %v", got, err)
		}
	case <-time.After(stepWait):
		t.Fatal("kept paging")
	}
}
