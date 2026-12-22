package sdk

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type countedUpstream struct {
	*httptest.Server
	conns atomic.Int64
	left  chan time.Time
}

func newCountedUpstream(t *testing.T, afterLastFrame func(r *http.Request), frames ...string) *countedUpstream {
	t.Helper()
	u := &countedUpstream{left: make(chan time.Time, 1)}
	u.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sseBody(frames...))
		w.(http.Flusher).Flush()
		afterLastFrame(r)
		if r.Context().Err() != nil {
			select {
			case u.left <- time.Now():
			default:
			}
		}
	}))
	u.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			u.conns.Add(1)
		}
	}
	u.Start()
	t.Cleanup(u.Close)
	return u
}

var opened = llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r"}}

func untilLeft(r *http.Request) { <-r.Context().Done() }

func serveRelay(t *testing.T, url string) (socket string, returned <-chan time.Time) {
	t.Helper()
	client := NewClient()
	t.Cleanup(client.CloseIdleConnections)
	done := make(chan time.Time, 1)
	socket, _, _ = startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Generate: func(ctx context.Context, _ Call, out *Stream) error {
		defer func() { done <- time.Now() }()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("{}"))
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		return RelayStream(ctx, resp.Body, out, &scriptedDecoder{frames: map[string]frameResult{
			"start":  {events: []llm.Event{opened}},
			"finish": {events: []llm.Event{finish}},
		}})
	}})
	return socket, done
}

func leaveAfter(t *testing.T, socket, event string) time.Time {
	t.Helper()
	conn := dial(t, socket)
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpGenerate, Request: &llm.Request{Model: "m", Stream: true}}); err != nil {
		t.Fatal(err)
	}
	for {
		var reply protocol.Reply
		if err := protocol.ReadFrame(conn, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Type == event {
			return time.Now()
		}
		if reply.Event.Terminal() {
			t.Fatalf("the reply ended with %+v before %s", reply.Event, event)
		}
	}
}

func receive(t *testing.T, c <-chan time.Time, what string) time.Time {
	t.Helper()
	select {
	case at := <-c:
		return at
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: still waiting after 10s", what)
		return time.Time{}
	}
}

func TestEndedReplyLeavesItsConnectionForTheNextTurn(t *testing.T) {
	u := newCountedUpstream(t, func(*http.Request) { time.Sleep(5 * time.Millisecond) }, "start", "finish")
	socket, returned := serveRelay(t, u.URL)
	const turns = 20
	for range turns {
		leaveAfter(t, socket, llm.EventFinish)
		receive(t, returned, "the handler to return")
	}
	if n := u.conns.Load(); n != 1 {
		t.Errorf("%d turns opened %d upstream connections, want 1", turns, n)
	}
}

func TestBodyThatNeverEndsIsClosedAfterTheReply(t *testing.T) {
	u := newCountedUpstream(t, untilLeft, "start", "finish")
	socket, returned := serveRelay(t, u.URL)
	ended := leaveAfter(t, socket, llm.EventFinish)
	if d := receive(t, returned, "the handler to return").Sub(ended); d > 2*time.Second {
		t.Errorf("the handler returned %v after the reply ended, want about %v", d, afterEndWait)
	}
	receive(t, u.left, "the upstream request to be closed")
}

func TestRelayStreamClosesABodyThatNeverEnds(t *testing.T) {
	r, w := io.Pipe()
	go func() { _, _ = io.WriteString(w, sseBody("finish")) }()
	out := &collector{}
	dec := &scriptedDecoder{frames: map[string]frameResult{"finish": {events: []llm.Event{finish}}}}
	if err := RelayStream(context.Background(), r, out, dec); err != nil {
		t.Fatal(err)
	}
	if len(out.events) != 1 {
		t.Errorf("sent %v, want the finish", out.events)
	}
	_ = r.CloseWithError(errors.New("RelayStream left the body open"))
	if _, err := w.Write([]byte("x")); err != io.ErrClosedPipe {
		t.Errorf("writing to the body after RelayStream returned: %v, want %v", err, io.ErrClosedPipe)
	}
}

type endlessBody struct {
	io.Reader
	read int
}

func (b *endlessBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if err == io.EOF {
		n, err = len(p), nil
	}
	b.read += n
	return n, err
}

func (*endlessBody) Close() error { return nil }

func TestRelayStreamReadsALimitedAmountAfterTheReply(t *testing.T) {
	body := &endlessBody{Reader: strings.NewReader(sseBody("finish"))}
	dec := &scriptedDecoder{frames: map[string]frameResult{"finish": {events: []llm.Event{finish}}}}
	if err := RelayStream(context.Background(), body, &collector{}, dec); err != nil {
		t.Fatal(err)
	}
	if most := afterEndBytes + 8<<10; body.read > most {
		t.Errorf("read %d bytes, want at most %d", body.read, most)
	}
}

func TestHandlerBusyAfterItsReplyIsCancelled(t *testing.T) {
	cancelled := make(chan time.Time, 1)
	socket, _, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Generate: func(ctx context.Context, _ Call, out *Stream) error {
		for _, ev := range []llm.Event{opened, finish} {
			if err := out.Send(ev); err != nil {
				return err
			}
		}
		<-ctx.Done()
		cancelled <- time.Now()
		return nil
	}})
	leaveAfter(t, socket, llm.EventFinish)
	receive(t, cancelled, "the handler's context to be cancelled")
}

func TestClientLeavingMidReplyStopsTheUpstreamAtOnce(t *testing.T) {
	u := newCountedUpstream(t, untilLeft, "start")
	socket, returned := serveRelay(t, u.URL)
	var took []time.Duration
	for range 5 {
		left := leaveAfter(t, socket, llm.EventResponseStart)
		took = append(took, receive(t, u.left, "the upstream request to be cancelled").Sub(left))
		receive(t, returned, "the handler to return")
	}
	t.Logf("upstream cancelled after %v", took)
	if fastest := slices.Min(took); fastest >= endedCallGrace/2 {
		t.Errorf("the upstream request was cancelled after %v at the fastest, want at once", fastest)
	}
}
