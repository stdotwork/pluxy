package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const listenSecret = "sk-listen-secret-97531"

func listenFake(mode string) {
	minor, ops := protocol.HostMinor, []string{protocol.OpAttach}
	switch mode {
	case "listen-76":
		minor = 76
	case "listen-current":
		minor = protocol.Minor
	case "listen-old":
		minor = protocol.HostMinor - 1
	case "listen-noattach":
		ops = []string{protocol.OpGenerate}
	}
	exitWhenStdinCloses()
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult}, Info: &protocol.Info{
					ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor, Operations: ops}})
				conn.Close()
			case protocol.OpAttach:
				_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeAttachReady})
				listenConn(conn)
			}
		}()
	}
}

func listenConn(conn net.Conn) {
	if b, err := os.ReadFile("calls.json"); err == nil {
		var calls []protocol.AttachFrame
		_ = json.Unmarshal(b, &calls)
		for _, f := range calls {
			_ = protocol.WriteFrame(conn, f)
		}
	}
	if _, err := os.Stat("stall"); err == nil {
		for {
			if _, err := os.Stat("go"); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	lf, _ := os.OpenFile("frames.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	defer lf.Close()
	frames := protocol.NewFrameReader(conn)
	for {
		var f protocol.AttachFrame
		if frames.Read(&f) != nil {
			fmt.Fprintln(lf, "closed")
			return
		}
		b, _ := json.Marshal(f)
		fmt.Fprintf(lf, "%s\n", b)
	}
}

type fakeHostCall struct {
	pkg, method string
	params      json.RawMessage
}

type fakeHostCalls struct {
	mu        sync.Mutex
	calls     []fakeHostCall
	listens   [][]string
	feed      chan protocol.Event
	release   chan struct{}
	deaf      bool
	answering json.RawMessage
}

func (f *fakeHostCalls) Listen(pkg string, types []string) Feed {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listens = append(f.listens, types)
	return fakeFeed{f.feed}
}

func (f *fakeHostCalls) Call(ctx context.Context, pkg, method string, params json.RawMessage) (json.RawMessage, *llm.Error) {
	f.mu.Lock()
	f.calls = append(f.calls, fakeHostCall{pkg, method, params})
	release, deaf := f.release, f.deaf
	f.mu.Unlock()
	switch {
	case release != nil && deaf:
		<-release
	case release != nil:
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	if f.answering != nil {
		return f.answering, nil
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (f *fakeHostCalls) recorded() []fakeHostCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeHostCall(nil), f.calls...)
}

type fakeFeed struct{ c chan protocol.Event }

func (f fakeFeed) Events() <-chan protocol.Event { return f.c }
func (f fakeFeed) Close()                        {}

type listener struct {
	mode        string
	events      []string
	permissions []string
	calls       []protocol.AttachFrame
	stall       bool
	log         io.Writer
	callLimit   time.Duration
}

func listenerDir(t *testing.T, l listener) string {
	t.Helper()
	dir := testenv.Dir(t)
	program := testenv.Program(t, dir, "ext")
	m := map[string]any{"manifest_version": 2, "id": "hosttest/" + l.mode, "version": "0.0.0", "title": "Listener", "summary": "Listens.",
		"protocol": []int{protocol.Version}, "programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: program}}
	if l.permissions != nil {
		m["permissions"] = l.permissions
	}
	if l.events != nil {
		m["contributes"] = map[string]any{"events": l.events}
	}
	files := map[string]any{ManifestFile: m}
	if l.calls != nil {
		files["calls.json"] = l.calls
	}
	for name, v := range files {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if l.stall {
		if err := os.WriteFile(filepath.Join(dir, "stall"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func startListener(t *testing.T, l listener, fake *fakeHostCalls) (*Managed, string) {
	t.Helper()
	dir := listenerDir(t, l)
	if l.log == nil {
		l.log = io.Discard
	}
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, DefaultPolicy(), Options{Log: l.log, Host: fake, hostCallLimit: l.callLimit,
		Settings: func(*Manifest) (Settings, error) {
			return Settings{Values: json.RawMessage(`{}`), Secrets: []string{listenSecret}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	g.logf = t.Logf
	t.Cleanup(g.Stop)
	return g, dir
}

func hostCall(id, method string, params any) protocol.AttachFrame {
	var raw json.RawMessage
	if params != nil {
		raw, _ = json.Marshal(params)
	}
	return protocol.AttachFrame{Type: protocol.TypeHost, ID: id, Method: method, Params: raw}
}

func readFrames(t *testing.T, dir string) []protocol.AttachFrame {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(dir, "frames.log"))
	var out []protocol.AttachFrame
	for line := range strings.SplitSeq(wholeLines(b), "\n") {
		if line == "" || line == "closed" {
			continue
		}
		var f protocol.AttachFrame
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			t.Fatalf("frames.log line %q: %v", line, err)
		}
		out = append(out, f)
	}
	return out
}

func waitResults(t *testing.T, dir string, n int) map[string]protocol.AttachFrame {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		results := map[string]protocol.AttachFrame{}
		for _, f := range readFrames(t, dir) {
			if f.Type == protocol.TypeHostResult {
				results[f.ID] = f
			}
		}
		if len(results) >= n {
			return results
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d host results, want %d", len(results), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestListenerGetsEventsInOrderWithWhatItLostCounted(t *testing.T) {
	fake := &fakeHostCalls{feed: make(chan protocol.Event, 1024)}
	_, dir := startListener(t, listener{mode: "listen", events: []string{protocol.EventCoreStarted}, stall: true}, fake)
	if len(fake.listens) != 1 || len(fake.listens[0]) != 1 || fake.listens[0][0] != protocol.EventCoreStarted {
		t.Fatalf("listened to %v, want once to core.started", fake.listens)
	}
	const burst = 8000
	var lost uint64
	at := time.Now().UTC()
	for id := uint64(1); id <= burst; id++ {
		select {
		case fake.feed <- protocol.Event{ID: id, Type: protocol.EventCoreStarted, At: at, Lost: lost}:
			lost = 0
		default:
			lost++
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fake.feed <- protocol.Event{ID: burst + 1, Type: protocol.EventCoreStarted, At: at, Lost: lost}
	var events []protocol.Event
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		events = events[:0]
		for _, f := range readFrames(t, dir) {
			if f.Type != protocol.TypeEvent || f.Event == nil || !strings.HasPrefix(f.ID, "c-") {
				t.Fatalf("frame %+v, want only event frames with core's ids", f)
			}
			events = append(events, *f.Event)
		}
		if len(events) > 0 && events[len(events)-1].ID == burst+1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the program read %d events and not the last one", len(events))
		}
	}
	var prev, dropped uint64
	for _, ev := range events {
		if ev.ID <= prev || ev.ID-prev-1 != ev.Lost {
			t.Fatalf("event %d after %d says lost %d: events must come in order, each counting the ones missed before it", ev.ID, prev, ev.Lost)
		}
		dropped += ev.Lost
		prev = ev.ID
	}
	if dropped == 0 || uint64(len(events))+dropped != burst+1 {
		t.Fatalf("%d events read and %d lost, want some lost and %d in all", len(events), dropped, burst+1)
	}
}

func TestUsageDetailsRequireMinor77(t *testing.T) {
	const success = `{"seq":7,"timestamp":"2026-12-01T09:30:00Z","endpoint":"/v1/chat/completions","stream":false,"model":"m","chain_step":2,"chain_model":"reserve","reply_note":"empty","failed":false,"latency_ms":42,"tokens":{},"cost_usd":0.05,"cost_estimated":true}`
	const failure = `{"seq":8,"timestamp":"2026-12-01T09:31:00Z","endpoint":"/v1/chat/completions","stream":false,"model":"m","pinned_account":"acc_12345678","failed":true,"status":429,"latency_ms":1,"tokens":{}}`
	for _, mode := range []string{"listen-76", "listen-current"} {
		t.Run(mode, func(t *testing.T) {
			records := []string{success, failure}
			fake := &fakeHostCalls{feed: make(chan protocol.Event, 2), answering: json.RawMessage(`{"events":[` + success + `,` + failure + `],"next":8,"more":true}`)}
			_, dir := startListener(t, listener{mode: mode, events: []string{protocol.EventRequestFinished}, permissions: []string{protocol.PermUsageRead},
				calls: []protocol.AttachFrame{hostCall("h-1", protocol.HostUsageQuery, protocol.UsageQuery{Limit: 2})}}, fake)
			for i, record := range records {
				fake.feed <- protocol.Event{ID: uint64(i + 1), Type: protocol.EventRequestFinished, At: time.Now().UTC(), Data: json.RawMessage(record)}
			}
			var page struct {
				Events []json.RawMessage
				Next   uint64
				More   bool
			}
			result := waitResults(t, dir, 1)["h-1"]
			if err := json.Unmarshal(result.Result, &page); err != nil || len(page.Events) != 2 || page.Next != 8 || !page.More {
				t.Fatalf("usage.query = %+v, %v", result, err)
			}
			var events []json.RawMessage
			for deadline := time.Now().Add(10 * time.Second); len(events) < 2; time.Sleep(5 * time.Millisecond) {
				events = events[:0]
				for _, f := range readFrames(t, dir) {
					if f.Event != nil && f.Event.Type == protocol.EventRequestFinished {
						events = append(events, f.Event.Data)
					}
				}
				if time.Now().After(deadline) {
					t.Fatalf("got %d request.finished events, want 2", len(events))
				}
			}
			for i, record := range records {
				var want map[string]json.RawMessage
				if err := json.Unmarshal([]byte(record), &want); err != nil {
					t.Fatal(err)
				}
				if mode == "listen-76" {
					for _, key := range []string{"chain_model", "reply_note", "pinned_account", "cost_estimated"} {
						delete(want, key)
					}
				}
				for path, data := range map[string]json.RawMessage{"request.finished": events[i], "usage.query": page.Events[i]} {
					var got map[string]json.RawMessage
					if err := json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(got, want) {
						t.Errorf("%s: got %s, want %s", path, data, want)
					}
				}
			}
		})
	}
}

func TestHostCallsAreCheckedBeforeCoreSeesThem(t *testing.T) {
	fake := &fakeHostCalls{feed: make(chan protocol.Event)}
	calls := []protocol.AttachFrame{
		hostCall("h-1", protocol.HostUsageQuery, map[string]any{}),
		hostCall("h-2", "files.read", nil),
		hostCall("h-3", protocol.HostNotify, protocol.Notify{Title: "key " + listenSecret, Body: "the key is " + listenSecret + "."}),
		hostCall("h-4", protocol.HostEventsEmit, protocol.Emit{Event: "seen", Data: json.RawMessage(`{"key":"` + listenSecret + `"}`)}),
	}
	_, dir := startListener(t, listener{mode: "listen", events: []string{protocol.EventQuotaUpdated}, permissions: []string{protocol.PermQuotaRead, protocol.PermNotify}, calls: calls}, fake)
	results := waitResults(t, dir, 4)
	if e := results["h-1"].Error; e == nil || e.Code != protocol.CodePermissionDenied || !strings.Contains(e.Message, protocol.PermUsageRead) {
		t.Errorf("usage.query without usage.read: %+v", results["h-1"])
	}
	if e := results["h-2"].Error; e == nil || e.Code != llm.CodeUnsupported {
		t.Errorf("an unknown method: %+v", results["h-2"])
	}
	for _, id := range []string{"h-3", "h-4"} {
		if r := results[id]; r.Error != nil || string(r.Result) != `{"ok":true}` {
			t.Errorf("%s: %+v, want the fake's result", id, r)
		}
	}
	got := fake.recorded()
	if len(got) != 2 || got[0].method == got[1].method {
		t.Fatalf("core was called with %+v, want notify and events.emit only", got)
	}
	for _, c := range got {
		if c.pkg != "hosttest/listen" || strings.Contains(string(c.params), listenSecret) || !strings.Contains(string(c.params), protocol.Redacted) {
			t.Errorf("%s reached core as %s for %s, want the package's secret redacted", c.method, c.params, c.pkg)
		}
	}
}

func TestQuotaRefreshAndAccountModelsNeedTheirReadPermissions(t *testing.T) {
	for _, c := range []struct{ method, needs, other string }{
		{protocol.HostQuotaRefresh, protocol.PermQuotaRead, protocol.PermAccountsRead},
		{protocol.HostAccountsModels, protocol.PermAccountsRead, protocol.PermQuotaRead},
	} {
		t.Run(c.method, func(t *testing.T) {
			fake := &fakeHostCalls{feed: make(chan protocol.Event)}
			call := []protocol.AttachFrame{hostCall("r-1", c.method, protocol.AccountRef{Account: "a"})}
			_, dir := startListener(t, listener{mode: "listen", events: []string{protocol.EventCoreStarted}, permissions: []string{c.other}, calls: call}, fake)
			if e := waitResults(t, dir, 1)["r-1"].Error; e == nil || e.Code != protocol.CodePermissionDenied || !strings.Contains(e.Message, c.needs) {
				t.Errorf("%s without %s: %+v, want permission_denied naming it", c.method, c.needs, e)
			}
			if got := fake.recorded(); len(got) != 0 {
				t.Errorf("core was called with %+v, want no call", got)
			}

			fake = &fakeHostCalls{feed: make(chan protocol.Event)}
			_, dir = startListener(t, listener{mode: "listen", events: []string{protocol.EventCoreStarted}, permissions: []string{c.needs}, calls: call}, fake)
			if r := waitResults(t, dir, 1)["r-1"]; r.Error != nil || string(r.Result) != `{"ok":true}` {
				t.Errorf("%s with %s: %+v, want the fake's result", c.method, c.needs, r)
			}
			if got := fake.recorded(); len(got) != 1 || got[0].method != c.method {
				t.Errorf("core was called with %+v, want %s once", got, c.method)
			}
		})
	}
}

func TestTheSeventeenthWaitingHostCallIsRateLimited(t *testing.T) {
	fake := &fakeHostCalls{feed: make(chan protocol.Event), release: make(chan struct{})}
	var calls []protocol.AttachFrame
	for i := 1; i <= protocol.MaxHostCallsWaiting+1; i++ {
		calls = append(calls, hostCall(fmt.Sprintf("k-%d", i), protocol.HostStateGet, protocol.StateKey{Key: "k"}))
	}
	_, dir := startListener(t, listener{mode: "listen", events: []string{protocol.EventCoreStarted}, calls: calls}, fake)
	first := waitResults(t, dir, 1)
	last := first["k-17"]
	if len(first) != 1 || last.Error == nil || last.Error.Code != llm.CodeRateLimit {
		t.Fatalf("results while 16 calls wait: %+v, want the 17th refused with rate_limit", first)
	}
	for deadline := time.Now().Add(5 * time.Second); len(fake.recorded()) < protocol.MaxHostCallsWaiting; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("core got %d calls, want 16", len(fake.recorded()))
		}
	}
	close(fake.release)
	all := waitResults(t, dir, protocol.MaxHostCallsWaiting+1)
	for i := 1; i <= protocol.MaxHostCallsWaiting; i++ {
		if r := all[fmt.Sprintf("k-%d", i)]; r.Error != nil || r.Result == nil {
			t.Errorf("call %d: %+v", i, r)
		}
	}
	if n := len(fake.recorded()); n != protocol.MaxHostCallsWaiting {
		t.Errorf("core got %d calls, want 16", n)
	}
}

func TestAProgramBelowMinor42SendingHostFramesIsSkipped(t *testing.T) {
	log := &syncBuffer{}
	fake := &fakeHostCalls{feed: make(chan protocol.Event)}
	_, dir := startListener(t, listener{mode: "listen-old", calls: []protocol.AttachFrame{hostCall("h-1", protocol.HostStateList, map[string]any{})}, log: log}, fake)
	log.waitFor(t, `"host" frame`)
	if got := fake.recorded(); len(got) != 0 {
		t.Errorf("core was called with %+v by a program below minor %d", got, protocol.HostMinor)
	}
	if frames := readFrames(t, dir); len(frames) != 0 {
		t.Errorf("the program was sent %+v, want nothing", frames)
	}
	if len(fake.listens) != 0 {
		t.Errorf("core listened for a package that lists no events: %v", fake.listens)
	}
}

func TestAListenerWhoseProgramCannotTakeEventsIsRefused(t *testing.T) {
	for _, mode := range []string{"listen-old", "listen-noattach"} {
		t.Run(mode, func(t *testing.T) {
			dir := listenerDir(t, listener{mode: mode, events: []string{protocol.EventCoreStarted}})
			fake := &fakeHostCalls{feed: make(chan protocol.Event)}
			g, err := Prepare(filepath.Join(dir, ManifestFile), 1, DefaultPolicy(), Options{Log: io.Discard, Host: fake})
			if err == nil {
				g.Stop()
				t.Fatal("a listener whose program cannot take events started")
			}
			if !strings.Contains(err.Error(), "listens to events, but its program does not take them") {
				t.Fatalf("error %v", err)
			}
			if len(fake.listens) != 0 {
				t.Errorf("core listened for a refused package: %v", fake.listens)
			}
		})
	}
}

func TestHostResultsWaitForRoomWhileTheProgramDoesNotRead(t *testing.T) {
	const sent = 200
	fake := &fakeHostCalls{feed: make(chan protocol.Event), answering: json.RawMessage(`"` + strings.Repeat("x", 128<<10) + `"`)}
	var calls []protocol.AttachFrame
	for i := range sent {
		calls = append(calls, hostCall(fmt.Sprintf("s-%d", i), protocol.HostStateGet, protocol.StateKey{Key: "k"}))
	}
	g, dir := startListener(t, listener{mode: "listen", events: []string{protocol.EventCoreStarted}, calls: calls, stall: true}, fake)
	seen := -1
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		n := len(fake.recorded())
		if n == seen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("core kept getting calls: %d", n)
		}
		seen = n
	}
	g.mu.Lock()
	a := g.ext.attach
	g.mu.Unlock()
	a.mu.Lock()
	frames, queued := len(a.queue), a.queued
	a.mu.Unlock()
	if seen >= sent || frames > maxQueuedFrames || queued > maxQueuedBytes {
		t.Fatalf("a program that does not read had %d of %d calls answered by core and %d frames of %d bytes queued, want at most %d frames and %d bytes",
			seen, sent, frames, queued, maxQueuedFrames, maxQueuedBytes)
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	results := waitResults(t, dir, sent)
	refused := 0
	for _, r := range results {
		if r.Error != nil && r.Error.Code == llm.CodeRateLimit {
			refused++
		}
	}
	if answered := len(results) - refused; answered != len(fake.recorded()) {
		t.Errorf("%d results, %d refused with rate_limit, and core answered %d calls", len(results), refused, len(fake.recorded()))
	}
}

func TestAHostCallPastItsTimeLimitIsAnsweredThoughCoreHasNotReturned(t *testing.T) {
	fake := &fakeHostCalls{feed: make(chan protocol.Event), release: make(chan struct{}), deaf: true}
	defer close(fake.release)
	_, dir := startListener(t, listener{mode: "listen", events: []string{protocol.EventCoreStarted}, callLimit: 100 * time.Millisecond,
		calls: []protocol.AttachFrame{hostCall("slow", protocol.HostStateGet, protocol.StateKey{Key: "k"})}}, fake)
	r := waitResults(t, dir, 1)["slow"]
	if r.Error == nil || r.Error.Code != llm.CodeUnavailable || !strings.Contains(r.Error.Message, "time limit") {
		t.Fatalf("a call core never returned from: %+v, want unavailable once its time limit passed", r)
	}
}

func TestAFrameWeighsWhatItTakesOnTheWire(t *testing.T) {
	escaped := strings.Repeat("\x01", 1<<16)
	f := protocol.AttachFrame{Type: protocol.TypeHostResult, ID: "h", Error: &llm.Error{Code: llm.CodeUnsupported, Message: escaped,
		Dropped: []string{strings.Repeat("d", 1<<16)}}}
	wire, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if w := frameWeight(f); w < len(wire) {
		t.Errorf("an error frame of %d bytes on the wire weighs %d", len(wire), w)
	}
}

func TestOversizedNotifyAndEmitParamsAreRefusedUnread(t *testing.T) {
	fake := &fakeHostCalls{feed: make(chan protocol.Event)}
	pad := strings.Repeat(" ", protocol.MaxEmitData+32<<10)
	calls := []protocol.AttachFrame{
		{Type: protocol.TypeHost, ID: "n", Method: protocol.HostNotify, Params: json.RawMessage(`{"title":"t","pad":"` + pad + `"}`)},
		{Type: protocol.TypeHost, ID: "e", Method: protocol.HostEventsEmit, Params: json.RawMessage(`{"event":"e","pad":"` + pad + `"}`)},
	}
	_, dir := startListener(t, listener{mode: "listen", events: []string{protocol.EventCoreStarted}, permissions: []string{protocol.PermNotify}, calls: calls}, fake)
	results := waitResults(t, dir, 2)
	for _, id := range []string{"n", "e"} {
		if e := results[id].Error; e == nil || e.Code != protocol.CodeTooLarge {
			t.Errorf("%s with oversized params: %+v, want too_large", id, results[id])
		}
	}
	if got := fake.recorded(); len(got) != 0 {
		t.Errorf("core was called with %d oversized calls", len(got))
	}
}
