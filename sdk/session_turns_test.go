package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type interruptMark struct {
	Turn  int  `json:"turn"`
	N     int  `json:"n"`
	Stray bool `json:"stray"`
}

type countingSession struct {
	mu        sync.Mutex
	seen      map[int]int
	arrived   chan int
	current   atomic.Int64
	inFlight  atomic.Int64
	delivered atomic.Int64
	problems  []string
	slow      bool
}

func (s *countingSession) problem(format string, args ...any) {
	s.mu.Lock()
	s.problems = append(s.problems, fmt.Sprintf(format, args...))
	s.mu.Unlock()
}

func (s *countingSession) Turn(_ context.Context, call Call, out *Stream) error {
	name, count, _ := strings.Cut(call.Request.Model, "/")
	turn, _ := strconv.Atoi(strings.TrimPrefix(name, "turn-"))
	want, _ := strconv.Atoi(count)
	if n := s.inFlight.Load(); n != 0 {
		s.problem("turn %d started with %d interrupts of the turn before still running", turn, n)
	}
	s.current.Store(int64(turn))
	if err := out.Start(llm.ResponseInfo{ID: fmt.Sprintf("resp-%d", turn)}); err != nil {
		return err
	}
	deadline := time.After(2 * time.Second)
	for got := 0; got < want; {
		select {
		case <-s.arrived:
			got++
		case <-deadline:
			s.problem("turn %d got %d of its %d interrupts within 2s", turn, got, want)
			got = want
		}
	}
	if err := out.Finish(llm.Finish{Reason: llm.FinishStop}, nil); err != nil {
		return err
	}
	if turn%3 == 0 {
		time.Sleep(time.Duration(rand.IntN(300)) * time.Microsecond)
	}
	return nil
}

func (s *countingSession) Interrupt(raw json.RawMessage) {
	s.inFlight.Add(1)
	defer s.inFlight.Add(-1)
	var m interruptMark
	if err := json.Unmarshal(raw, &m); err != nil {
		s.problem("interrupt %s: %v", raw, err)
		return
	}
	cur := s.current.Load()
	if m.Stray {
		if m.Turn == 0 || int64(m.Turn) != cur {
			s.problem("an interrupt sent with no turn running reached Interrupt while turn %d was current: %s", cur, raw)
		}
		return
	}
	if int64(m.Turn) != cur {
		s.problem("interrupt %d of turn %d ran while turn %d was current", m.N, m.Turn, cur)
	}
	s.mu.Lock()
	if next := s.seen[m.Turn]; m.N != next {
		s.problems = append(s.problems, fmt.Sprintf("turn %d: interrupt %d arrived when %d was next", m.Turn, m.N, next))
	}
	s.seen[m.Turn] = m.N + 1
	s.mu.Unlock()
	if s.slow && m.N%5 == 0 {
		time.Sleep(200 * time.Microsecond)
	}
	s.delivered.Add(1)
	s.arrived <- m.Turn
}

func (*countingSession) Close() {}

func openTestSession(t *testing.T, socket string) (net.Conn, protocol.Account) {
	t.Helper()
	conn := dial(t, socket)
	return conn, openSessionOn(t, conn)
}

func openSessionOn(t *testing.T, conn net.Conn) protocol.Account {
	t.Helper()
	a := writeSessionOpen(t, conn)
	readSessionReady(t, conn)
	return a
}

func writeSessionOpen(t *testing.T, conn net.Conn) protocol.Account {
	t.Helper()
	a := protocol.Account{ID: "a"}
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "s", Op: protocol.OpSession, Account: &a,
		Session: &protocol.SessionInfo{Format: protocol.SessionOpenAIResponses}}); err != nil {
		t.Fatal(err)
	}
	return a
}

func readSessionReady(t *testing.T, conn net.Conn) {
	t.Helper()
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Type != protocol.TypeSessionReady {
		t.Fatalf("session reply %+v, %v; want session.ready", r, err)
	}
}

func TestSessionTurnSentBeforeReady(t *testing.T) {
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session:  func(context.Context, SessionCall) (Session, error) { return &finishingSession{}, nil }}
	conn, side := net.Pipe()
	go (&server{ext: ext, conns: map[net.Conn]*callState{}}).handle(side)
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	a := writeSessionOpen(t, conn)
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "first"}}); err != nil {
		t.Fatal(err)
	}
	readSessionReady(t, conn)
	got := readTurn(t, conn)
	if got[len(got)-1].Type != llm.EventFinish || got[0].Response == nil || got[0].Response.ID != "first" {
		t.Fatalf("turn sent before session.ready: %+v", got)
	}
}

func readTurn(t *testing.T, conn net.Conn) []protocol.Reply {
	t.Helper()
	var got []protocol.Reply
	for {
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatalf("after %d frames of the turn: %v", len(got), err)
		}
		got = append(got, r)
		if r.Event.Terminal() {
			return got
		}
	}
}

func TestSessionDeliversEveryInterrupt(t *testing.T) {
	const total = 300
	seed := uint64(time.Now().UnixNano())
	rng := rand.New(rand.NewPCG(seed, seed>>1))
	t.Logf("seed %d", seed)
	sess := &countingSession{seen: map[int]int{}, arrived: make(chan int, total), slow: true}
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session:  func(context.Context, SessionCall) (Session, error) { return sess, nil }}
	socket, _, _ := startServe(t, ext)
	conn, a := openTestSession(t, socket)
	defer conn.Close()
	interrupt := func(m interruptMark) {
		raw, _ := json.Marshal(m)
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionInterrupt, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	interrupt(interruptMark{Stray: true})
	sent := 0
	for turn := 1; sent < total; turn++ {
		k := min(1+rng.IntN(40), total-sent)
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a,
			Request: &llm.Request{Model: fmt.Sprintf("turn-%d/%d", turn, k)}}); err != nil {
			t.Fatal(err)
		}
		for i := range k {
			if rng.IntN(2) == 0 {
				time.Sleep(time.Duration(rng.IntN(400)) * time.Microsecond)
			}
			interrupt(interruptMark{Turn: turn, N: i})
		}
		sent += k
		if got := readTurn(t, conn); got[len(got)-1].Type != llm.EventFinish {
			t.Fatalf("turn %d ended with %+v", turn, got[len(got)-1].Event)
		}
		interrupt(interruptMark{Turn: turn, Stray: true})
	}
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a,
		Request: &llm.Request{Model: "turn-0/0"}}); err != nil {
		t.Fatal(err)
	}
	readTurn(t, conn)
	if got := sess.delivered.Load(); got != total {
		t.Errorf("Interrupt got %d of the %d interrupts sent while their turn ran", got, total)
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	for i, p := range sess.problems {
		if i == 10 {
			t.Errorf("and %d more", len(sess.problems)-i)
			break
		}
		t.Error(p)
	}
}

func TestSessionEndsAtATurnSentWhileOneRuns(t *testing.T) {
	var turns atomic.Int64
	cancelled := make(chan struct{})
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session: func(context.Context, SessionCall) (Session, error) {
			return testSession{turn: func(ctx context.Context, _ Call, out *Stream) error {
				if turns.Add(1) > 1 {
					return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
				}
				if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
					return err
				}
				select {
				case <-ctx.Done():
					close(cancelled)
					return ctx.Err()
				case <-time.After(5 * time.Second):
					return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
				}
			}}, nil
		}}
	socket, _, _ := startServe(t, ext)
	conn, a := openTestSession(t, socket)
	defer conn.Close()
	turn := protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "m"}}
	if err := protocol.WriteFrame(conn, turn); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Type != llm.EventResponseStart {
		t.Fatalf("first event %+v, %v", r.Event, err)
	}
	if err := protocol.WriteFrame(conn, turn); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("a turn frame sent while a turn ran left the running turn going; want the session ended")
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		if err := protocol.ReadFrame(conn, &r); err != nil {
			if !errors.Is(err, io.EOF) {
				t.Errorf("reading after the second turn frame: %v, want the connection closed", err)
			}
			break
		}
		if r.Type != llm.EventError {
			t.Errorf("after the second turn frame: %+v, want only the running turn's error", r.Event)
		}
	}
	if n := turns.Load(); n != 1 {
		t.Errorf("Turn ran %d times, want once", n)
	}
}

func oversizeText(out *Stream, problems chan<- string) error {
	if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
		return err
	}
	_, err := out.StartItem(llm.ItemStart{Kind: llm.ItemToolCall, CallID: "c", Name: strings.Repeat("a", protocol.MaxFrame)})
	var le *llm.Error
	switch {
	case !errors.As(err, &le) || le.Code != llm.CodeInternal:
		problems <- fmt.Sprintf("StartItem of an oversize item returned %v, want an *llm.Error with code internal", err)
	case out.Finish(llm.Finish{Reason: llm.FinishStop}, nil) == nil:
		problems <- "Finish after the oversize item succeeded, want the reply ended"
	default:
		problems <- ""
	}
	return err
}

func checkOversizeError(t *testing.T, got []protocol.Reply) {
	t.Helper()
	last := got[len(got)-1]
	if last.Type != llm.EventError || last.Error == nil {
		t.Fatalf("reply ended with %+v, want an error event", last.Event)
	}
	e := last.Error
	if e.Code != llm.CodeInternal || !strings.Contains(e.Message, llm.EventItemStart+" event takes ") || !strings.Contains(e.Message, strconv.Itoa(protocol.MaxFrame)+"-byte frame limit") {
		t.Errorf("error %+v, want code internal naming the item.start event, its size and the frame limit", e)
	}
	for _, r := range got[:len(got)-1] {
		if r.Type != llm.EventResponseStart {
			t.Errorf("before the error: %+v, want only response.start", r.Event)
		}
	}
}

func TestOversizeEventEndsTheReplyWithAnError(t *testing.T) {
	problems := make(chan string, 2)
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(_ context.Context, _ Call, out *Stream) error {
			return oversizeText(out, problems)
		},
		Session: func(context.Context, SessionCall) (Session, error) {
			return testSession{turn: func(_ context.Context, call Call, out *Stream) error {
				if call.Request.Model == "small" {
					if err := out.Start(llm.ResponseInfo{ID: "r2"}); err != nil {
						return err
					}
					return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
				}
				return oversizeText(out, problems)
			}}, nil
		}}
	socket, _, _ := startServe(t, ext)

	t.Run("generate", func(t *testing.T) {
		conn := dial(t, socket)
		defer conn.Close()
		a := protocol.Account{ID: "a"}
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c", Op: protocol.OpGenerate, Account: &a, Request: &llm.Request{Model: "m"}}); err != nil {
			t.Fatal(err)
		}
		checkOversizeError(t, readTurn(t, conn))
		if p := <-problems; p != "" {
			t.Error(p)
		}
	})

	t.Run("session", func(t *testing.T) {
		conn, a := openTestSession(t, socket)
		defer conn.Close()
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "big"}}); err != nil {
			t.Fatal(err)
		}
		checkOversizeError(t, readTurn(t, conn))
		if p := <-problems; p != "" {
			t.Error(p)
		}
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "small"}}); err != nil {
			t.Fatal(err)
		}
		if got := readTurn(t, conn); got[len(got)-1].Type != llm.EventFinish {
			t.Errorf("the turn after the oversize one ended with %+v, want the session still serving turns", got[len(got)-1].Event)
		}
	})
}
