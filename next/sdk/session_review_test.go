package sdk

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type finishingSession struct {
	finish      chan struct{}
	interrupted chan struct{}
	inTurn      atomic.Int64
	turns       atomic.Int64
	overlapped  atomic.Bool
}

func (s *finishingSession) Turn(_ context.Context, call Call, out *Stream) error {
	if s.inTurn.Add(1) > 1 {
		s.overlapped.Store(true)
	}
	defer s.inTurn.Add(-1)
	s.turns.Add(1)
	if err := out.Start(llm.ResponseInfo{ID: call.Request.Model}); err != nil {
		return err
	}
	if call.Request.Model == "big" {
		<-s.finish
		raw, _ := json.Marshal(strings.Repeat("u", 8<<20))
		return out.Finish(llm.Finish{Reason: llm.FinishStop}, &llm.Usage{Raw: raw})
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

func (s *finishingSession) Interrupt(json.RawMessage) { close(s.interrupted) }
func (*finishingSession) Close()                      {}

func TestSessionTurnStaysOpenWhileItsTerminalFrameIsWritten(t *testing.T) {
	sess := &finishingSession{finish: make(chan struct{}), interrupted: make(chan struct{})}
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session:  func(context.Context, SessionCall) (Session, error) { return sess, nil }}
	conn, side := net.Pipe()
	go (&server{ext: ext, conns: map[net.Conn]*callState{}}).handle(side)
	defer conn.Close()
	a := openSessionOn(t, conn)
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "big"}}); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Type != llm.EventResponseStart {
		t.Fatalf("first event %+v, %v", r.Event, err)
	}
	close(sess.finish)
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		t.Fatal(err)
	}
	size := binary.BigEndian.Uint32(head[:])
	if size < 4<<20 {
		t.Fatalf("the frame after response.start is %d bytes, want the big finish frame", size)
	}
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionInterrupt, Raw: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "next"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sess.interrupted:
	case <-time.After(2 * time.Second):
		t.Error("an interrupt sent while the turn's finish frame was being written never reached Interrupt")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(conn, body); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &r); err != nil || r.Type != llm.EventFinish {
		t.Fatalf("the big turn ended with %+v, %v", r.Event, err)
	}
	got := readTurn(t, conn)
	if last := got[len(got)-1]; last.Type != llm.EventFinish || got[0].Response == nil || got[0].Response.ID != "next" {
		t.Errorf("the turn sent during the finish frame: %+v, want it answered as the next turn", got)
	}
	if sess.overlapped.Load() {
		t.Error("two Turns ran at once")
	}
	if n := sess.turns.Load(); n != 2 {
		t.Errorf("Turn ran %d times, want 2", n)
	}
}

type stuckInterruptSession struct {
	closed    chan struct{}
	cancelled chan struct{}
}

func (s *stuckInterruptSession) Turn(ctx context.Context, _ Call, out *Stream) error {
	if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
		return err
	}
	<-ctx.Done()
	close(s.cancelled)
	return ctx.Err()
}

func (s *stuckInterruptSession) Interrupt(json.RawMessage) { <-s.closed }
func (s *stuckInterruptSession) Close()                    { close(s.closed) }

func TestSessionNoticesCoreGoingWhileInterruptsWait(t *testing.T) {
	sess := &stuckInterruptSession{closed: make(chan struct{}), cancelled: make(chan struct{})}
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session:  func(context.Context, SessionCall) (Session, error) { return sess, nil }}
	socket, _, _ := startServe(t, ext)
	conn, a := openTestSession(t, socket)
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "m"}}); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Type != llm.EventResponseStart {
		t.Fatalf("first event %+v, %v", r.Event, err)
	}
	for i := range 48 {
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionInterrupt, Raw: json.RawMessage(strconv.Itoa(i))}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	conn.Close()
	for _, w := range []struct {
		c    chan struct{}
		what string
	}{{sess.cancelled, "the turn's context"}, {sess.closed, "Session.Close"}} {
		select {
		case <-w.c:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not end after core closed the connection with interrupts waiting", w.what)
		}
	}
}

func readAll(t *testing.T, conn net.Conn) []protocol.Reply {
	t.Helper()
	var got []protocol.Reply
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			return got
		}
		got = append(got, r)
	}
}

func wantTooLargeError(t *testing.T, got []protocol.Reply, frame string) {
	t.Helper()
	if len(got) == 0 {
		t.Fatalf("no frame came back, want an error naming the %s frame", frame)
	}
	last := got[len(got)-1]
	if last.Type != llm.EventError || last.Error == nil || last.Error.Code != llm.CodeInternal ||
		!strings.Contains(last.Error.Message, frame+" ") || !strings.Contains(last.Error.Message, "frame limit") {
		t.Errorf("last frame %+v, want an internal error naming the %s frame and the frame limit", last.Event, frame)
	}
}

func TestOversizeDiagnosticEndsTheReplyWithAnError(t *testing.T) {
	ext, peer := net.Pipe()
	defer peer.Close()
	got := make(chan []protocol.Reply, 1)
	go func() { got <- readAll(t, peer) }()
	capture := &captureLog{first: &exchange{req: protocol.UpstreamRequest{Method: "GET", URL: "https://upstream.test/"}, err: strings.Repeat("e", protocol.MaxFrame)}}
	out := &Stream{w: ext, capture: capture, red: newRedaction()}
	if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	err := out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
	var le *llm.Error
	if !errors.As(err, &le) {
		t.Errorf("Finish with an oversize diagnostic returned %v, want an *llm.Error", err)
	}
	if out.isBroken() {
		t.Error("the stream is marked broken after an oversize diagnostic")
	}
	ext.Close()
	replies := <-got
	wantTooLargeError(t, replies, protocol.TypeDiagnostic)
	if last := replies[len(replies)-1]; last.Error != nil && !strings.Contains(last.Error.Message, "diagnostic frame takes") {
		t.Errorf("error %q, want it to call the diagnostic a frame, not an event", last.Error.Message)
	}
}

func TestOversizeLoginPromptEndsTheLoginWithAnError(t *testing.T) {
	promptErr := make(chan error, 1)
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate:     func(context.Context, Call, *Stream) error { return nil },
		LoginMethods: []protocol.LoginMethod{{Method: "browser", Kind: protocol.LoginBrowser, Label: "Browser"}},
		Login: func(_ context.Context, _ LoginCall, s *LoginSession) (*protocol.Grant, error) {
			err := s.Prompt(protocol.Prompt{Kind: protocol.LoginBrowser, Message: strings.Repeat("m", protocol.MaxFrame)})
			promptErr <- err
			return nil, err
		}}
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "l", Op: protocol.OpLogin, Account: &protocol.Account{ID: "a"},
		Login: &protocol.Login{Method: "browser"}}); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, conn)
	var le *llm.Error
	if err := <-promptErr; !errors.As(err, &le) {
		t.Errorf("Prompt with an oversize message returned %v, want an *llm.Error", err)
	}
	wantTooLargeError(t, got, protocol.TypeLoginPrompt)
}

func TestOversizeLoginGrantEndsTheLoginWithAnError(t *testing.T) {
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate:     func(context.Context, Call, *Stream) error { return nil },
		LoginMethods: []protocol.LoginMethod{{Method: "browser", Kind: protocol.LoginBrowser, Label: "Browser"}},
		Login: func(context.Context, LoginCall, *LoginSession) (*protocol.Grant, error) {
			return &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: strings.Repeat("k", protocol.MaxFrame)}}, nil
		}}
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "l", Op: protocol.OpLogin, Account: &protocol.Account{ID: "a"},
		Login: &protocol.Login{Method: "browser"}}); err != nil {
		t.Fatal(err)
	}
	wantTooLargeError(t, readAll(t, conn), protocol.TypeLoginDone)
}

func TestSessionEndsWhenTooManyInterruptsWait(t *testing.T) {
	sess := &stuckInterruptSession{closed: make(chan struct{}), cancelled: make(chan struct{})}
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session:  func(context.Context, SessionCall) (Session, error) { return sess, nil }}
	socket, _, _ := startServe(t, ext)
	conn, a := openTestSession(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "m"}}); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Type != llm.EventResponseStart {
		t.Fatalf("first event %+v, %v", r.Event, err)
	}
	raw, _ := json.Marshal(strings.Repeat("i", 1<<20))
	for range 18 {
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionInterrupt, Raw: raw}); err != nil {
			break
		}
	}
	select {
	case <-sess.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the session went on with more than 16 MiB of interrupts waiting")
	}
}
