package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func quickPings(t *testing.T) {
	t.Helper()
	oldQuiet, oldPong := wsQuietBeforePing, wsPongTimeout
	wsQuietBeforePing, wsPongTimeout = 50*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { wsQuietBeforePing, wsPongTimeout = oldQuiet, oldPong })
}

func sendFrames(c *websocket.Conn, frames ...string) {
	for _, frame := range frames {
		_ = c.Write(context.Background(), websocket.MessageText, []byte(frame))
	}
}

func (p *frozenProxy) freeze() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frozen = true
}

func withinSeconds(t *testing.T, turn func(context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err := turn(ctx)
	if ctx.Err() != nil {
		t.Fatalf("the turn still waited on the dead socket after 20s: %v", err)
	}
	return err
}

func TestSocketThatDiesDuringATurnIsNoticed(t *testing.T) {
	quickPings(t)
	for name, answered := range map[string]bool{"before the answer": false, "in the middle of it": true} {
		t.Run(name, func(t *testing.T) {
			f := newFakeWS(t)
			proxy := newFrozenProxy(t, f.Listener.Addr().String())
			f.replies = func(c *websocket.Conn, _ []byte) {
				if answered {
					sendFrames(c, rateLimitsFrame)
					time.Sleep(20 * time.Millisecond)
				}
				proxy.freeze()
			}
			f.URL = "http://" + proxy.Addr().String()
			answersPings.Store(proxy.Addr().String(), true)
			t.Cleanup(func() { answersPings.Delete(proxy.Addr().String()) })
			s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
			call := sdk.Call{Account: acct, Request: wsRequest(t, `{"model":"gpt-test","input":[]}`)}
			err := withinSeconds(t, func(ctx context.Context) error { return s.Turn(ctx, call, &sdk.Stream{}) })
			var e *llm.Error
			lost := errors.As(err, &e) && e.ProviderCode == openairesponses.CodeUpstreamWebsocketLost
			if sdk.Retryable(err) == answered || lost != answered {
				t.Errorf("the turn ended with %v; want it retry-safe before an answer and upstream_websocket_lost after one", err)
			}
			if s.current() != nil {
				t.Error("the session kept the dead socket")
			}
		})
	}
}

func TestHeldSocketThatDiesDuringATurnIsNoticed(t *testing.T) {
	quickPings(t)
	u := newStatefulUpstream(t)
	proxy := newFrozenProxy(t, u.Listener.Addr().String())
	p := testSockets(t, nil)
	acct := newInputAccount(u, true)
	acct.Settings = raw(map[string]any{"base_url": "http://" + proxy.Addr().String(), "websockets": true, "send_only_new_input": true})
	c := newClaudeConversation()
	mustTurn(t, p, acct, c)
	answersPings.Store(proxy.Addr().String(), true)
	t.Cleanup(func() { answersPings.Delete(proxy.Addr().String()) })
	proxy.freeze()
	c.answered(1, "a")
	if err := withinSeconds(t, func(ctx context.Context) error {
		_, err := runTurnOn(ctx, p, acct, c.request(t))
		return err
	}); err == nil {
		t.Error("the turn on the dead socket ended without an error")
	}
	mustTurn(t, p, acct, c)
	if u.handshakes != 2 {
		t.Errorf("%d handshakes, want the next turn on a socket of its own", u.handshakes)
	}
}

func dialFake(t *testing.T, f *fakeWS) (*wsSession, *wsConn) {
	t.Helper()
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	a, _ := accountOf(acct.Credential)
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, err := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.dial(t.Context(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}

func relayTurn(t *testing.T, s *wsSession, c *wsConn, out eventSender) error {
	t.Helper()
	turn := make(chan struct{})
	defer close(turn)
	c.mu.Lock()
	c.turn = turn
	c.mu.Unlock()
	if err := c.c.Write(t.Context(), websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	go c.watch(turn, 0)
	return s.relay(t.Context(), c, out, newRepairs())
}

func TestUpstreamThatAnswersNoPingKeepsItsTurn(t *testing.T) {
	quickPings(t)
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		frames := turnFrames(1)
		sendFrames(c, frames[0])
		time.Sleep(5 * (wsQuietBeforePing + wsPongTimeout))
		sendFrames(c, frames[1:]...)
	}
	s, c := dialFake(t, f)
	if err := relayTurn(t, s, c, &collected{}); err != nil {
		t.Errorf("a quiet turn of an upstream that never answered a ping was cut: %v", err)
	}
}

type slowClient struct {
	collected
	pause time.Duration
}

func (c *slowClient) Send(ev llm.Event) error {
	if ev.Type == llm.EventTextDelta {
		time.Sleep(c.pause)
	}
	return c.collected.Send(ev)
}

func TestSlowClientKeepsItsSocket(t *testing.T) {
	quickPings(t)
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) { sendFrames(c, turnFrames(1)...) }
	host := f.Listener.Addr().String()
	answersPings.Store(host, true)
	t.Cleanup(func() { answersPings.Delete(host) })
	s, c := dialFake(t, f)
	if err := relayTurn(t, s, c, &slowClient{pause: 5 * (wsQuietBeforePing + wsPongTimeout)}); err != nil {
		t.Errorf("a client that reads slowly lost its turn: %v", err)
	}
}

func TestPongAfterATurnDoesNotProveThatPingsAreAnsweredDuringOne(t *testing.T) {
	quickPings(t)
	f := newFakeWS(t)
	host := f.Listener.Addr().String()
	t.Cleanup(func() { answersPings.Delete(host) })
	turns, thinking := 0, 5*(wsQuietBeforePing+wsPongTimeout)
	f.replies = func(c *websocket.Conn, _ []byte) {
		turns++
		frames := turnFrames(turns)
		sendFrames(c, frames[0])
		if turns == 2 {
			time.Sleep(thinking)
		}
		sendFrames(c, frames[1:]...)
	}
	s, c := dialFake(t, f)
	if err := relayTurn(t, s, c, &collected{}); err != nil {
		t.Fatal(err)
	}
	if err := c.c.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := relayTurn(t, s, c, &collected{}); err != nil {
		t.Errorf("a quiet turn was cut although the upstream answers pings only between turns: %v", err)
	}
}

type pausedReads struct {
	net.Listener
	paused *sync.RWMutex
}

func (l pausedReads) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	return pausedConn{c, l.paused}, err
}

type pausedConn struct {
	net.Conn
	paused *sync.RWMutex
}

func (c pausedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.paused.RLock()
	defer c.paused.RUnlock()
	return n, err
}

func newReadingUpstream(t *testing.T, answer func(c *websocket.Conn, turn int, paused *sync.RWMutex)) *fakeWS {
	t.Helper()
	paused := &sync.RWMutex{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		requests := make(chan struct{}, 10)
		go func() {
			defer close(requests)
			for {
				if _, _, err := c.Read(context.Background()); err != nil {
					return
				}
				requests <- struct{}{}
			}
		}()
		turn := 0
		for range requests {
			turn++
			answer(c, turn, paused)
		}
	}))
	srv.Listener = pausedReads{srv.Listener, paused}
	srv.Start()
	t.Cleanup(srv.Close)
	t.Cleanup(func() { answersPings.Delete(srv.Listener.Addr().String()) })
	return &fakeWS{Server: srv}
}

func TestPongDuringATurnProvesThatPingsAreAnswered(t *testing.T) {
	quickPings(t)
	quiet := 20 * wsQuietBeforePing
	f := newReadingUpstream(t, func(c *websocket.Conn, _ int, _ *sync.RWMutex) {
		frames := turnFrames(1)
		sendFrames(c, frames[0])
		time.Sleep(quiet)
		sendFrames(c, frames[1:]...)
	})
	s, c := dialFake(t, f)
	if err := relayTurn(t, s, c, &collected{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := answersPings.Load(f.Listener.Addr().String()); !ok {
		t.Error("the upstream answered pings while it was quiet, but pluxy did not learn it")
	}
}

func TestPongBetweenFramesDoesNotProveThatPingsAreAnsweredInTheQuiet(t *testing.T) {
	quickPings(t)
	thinking, breath := 5*(wsQuietBeforePing+wsPongTimeout), wsQuietBeforePing/5
	f := newReadingUpstream(t, func(c *websocket.Conn, turn int, paused *sync.RWMutex) {
		frames := turnFrames(turn)
		if turn == 1 {
			for range 30 {
				sendFrames(c, rateLimitsFrame)
				time.Sleep(breath)
			}
		} else {
			sendFrames(c, frames[0])
			paused.Lock()
			time.Sleep(thinking)
			paused.Unlock()
			time.Sleep(breath)
			frames = frames[1:]
		}
		sendFrames(c, frames...)
	})
	s, c := dialFake(t, f)
	for turn := range 3 {
		if err := relayTurn(t, s, c, &collected{}); err != nil {
			t.Fatalf("turn %d was cut although the upstream answers pings only between frames: %v", turn+1, err)
		}
	}
}

type stuckConn struct {
	net.Conn
	stuck  *atomic.Bool
	closed chan struct{}
	once   *sync.Once
}

func (c stuckConn) Write(p []byte) (int, error) {
	if c.stuck.Load() {
		<-c.closed
		return 0, net.ErrClosed
	}
	return c.Conn.Write(p)
}

func (c stuckConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func TestPingThatCannotBeWrittenLeavesTheTurnRetryable(t *testing.T) {
	quickPings(t)
	wsPongTimeout = 10 * time.Second
	var stuck atomic.Bool
	old := wsClient
	wsClient = newWSClient(func(tr *http.Transport) {
		dial := tr.DialContext
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dial(ctx, network, addr)
			return stuckConn{c, &stuck, make(chan struct{}), &sync.Once{}}, err
		}
	})
	t.Cleanup(func() { wsClient = old })
	f := newFakeWS(t)
	f.replies = func(*websocket.Conn, []byte) { stuck.Store(true) }
	host := f.Listener.Addr().String()
	answersPings.Store(host, true)
	t.Cleanup(func() { answersPings.Delete(host) })
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	call := sdk.Call{Account: acct, Request: wsRequest(t, `{"model":"gpt-test","input":[]}`)}
	err := withinSeconds(t, func(ctx context.Context) error { return s.Turn(ctx, call, &sdk.Stream{}) })
	if !sdk.Retryable(err) {
		t.Errorf("nothing was answered, but the turn ended with %v, which is not retried", err)
	}
}
