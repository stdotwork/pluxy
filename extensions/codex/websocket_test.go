package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/internal/exttest"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase/wirecasetest"
)

func TestSessionsAreOnForOpenAIsHostsUnlessTurnedOff(t *testing.T) {
	key := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}
	for _, c := range []struct {
		settings string
		format   string
		scope    string
	}{
		{`{"websockets":false}`, protocol.SessionOpenAIResponses, llm.ScopeCredential},
		{`{"base_url":"https://chatgpt.com/backend-api/codex","websockets":false}`, protocol.SessionOpenAIResponses, llm.ScopeCredential},
		{`{"base_url":"https://relay.example.com/v1"}`, protocol.SessionOpenAIResponses, llm.ScopeCredential},
		{`{}`, "other.kind", llm.ScopeRequest},
	} {
		_, err := openSession(context.Background(), sdk.SessionCall{Format: c.format,
			Account: protocol.Account{ID: "a", Settings: json.RawMessage(c.settings), Credential: key}})
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != c.scope {
			t.Errorf("settings %s, kind %s: %v; want unsupported on the %s", c.settings, c.format, err, c.scope)
		}
	}
	for _, settings := range []string{`{}`, `{"base_url":"https://chatgpt.com/backend-api/codex"}`, `{"base_url":"https://API.openai.com/v1/"}`,
		`{"websockets":true}`, `{"base_url":"https://relay.example.com/v1","websockets":true}`} {
		s, err := openSession(context.Background(), sdk.SessionCall{Format: protocol.SessionOpenAIResponses,
			Account: protocol.Account{ID: "a", Settings: json.RawMessage(settings), Credential: key}})
		if err != nil {
			t.Fatalf("settings %s: %v", settings, err)
		}
		s.Close()
	}
}

func TestRefusedUpgradeLeavesTheTurnToHTTP(t *testing.T) {
	for _, c := range []struct {
		status      int
		unsupported bool
	}{
		{http.StatusUpgradeRequired, true},
		{http.StatusNotFound, true},
		{http.StatusMethodNotAllowed, true},
		{http.StatusBadRequest, true},
		{http.StatusNotImplemented, true},
		{http.StatusUnauthorized, false},
		{http.StatusTooManyRequests, false},
		{http.StatusServiceUnavailable, false},
	} {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(c.status) }))
		acct := protocol.Account{ID: "a", Settings: json.RawMessage(`{"base_url":"` + up.URL + `","websockets":true}`),
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}}
		s, err := openSession(context.Background(), sdk.SessionCall{Format: protocol.SessionOpenAIResponses, Account: acct})
		if err != nil {
			t.Fatal(err)
		}
		err = s.Turn(context.Background(), sdk.Call{Account: acct, Request: wsRequest(t, `{"model":"gpt-test","input":[]}`)}, &sdk.Stream{})
		var e *llm.Error
		unsupported := errors.As(err, &e) && e.Code == llm.CodeUnsupported && e.Scope == llm.ScopeCredential &&
			e.ProviderCode == openairesponses.CodeUpstreamWebsocketRefused
		if unsupported != c.unsupported {
			t.Errorf("upgrade answered %d: %v; want unsupported on the credential %v", c.status, err, c.unsupported)
		}
		s.Close()
		up.Close()
	}
}

func TestLostError(t *testing.T) {
	var e *llm.Error
	if err := lostError(websocket.CloseError{Code: websocket.StatusMessageTooBig, Reason: "frame too large"}); !errors.As(err, &e) ||
		e.ProviderCode != openairesponses.CodeMessageTooBig || e.Message != "frame too large" || e.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("1009: %+v", err)
	}
	for _, err := range []error{websocket.CloseError{Code: websocket.StatusAbnormalClosure}, io.EOF} {
		if got := lostError(err); !errors.As(got, &e) || e.ProviderCode != openairesponses.CodeUpstreamWebsocketLost || e.Scope != llm.ScopeRequest {
			t.Errorf("%v: %+v; want upstream_websocket_lost on the request", err, got)
		}
	}
	if err := lostError(websocket.CloseError{Code: websocket.StatusInternalError}); !errors.As(err, &e) ||
		e.Code != llm.CodeUpstream || e.ProviderCode != "" {
		t.Errorf("1011: %+v; want an upstream failure", err)
	}
}

func TestFrameErrorStatus(t *testing.T) {
	for status, code := range map[int]string{
		http.StatusUnauthorized:    llm.CodeAuth,
		http.StatusTooManyRequests: llm.CodeRateLimit,
		http.StatusBadRequest:      llm.CodeInvalidRequest,
		http.StatusBadGateway:      llm.CodeUpstream,
	} {
		data, _ := json.Marshal(map[string]any{"type": "error", "status": status, "error": map[string]any{"message": "no"}})
		var e *llm.Error
		if err := frameError(data, &llm.Error{Code: llm.CodeUpstream, Message: "no"}, "", false); !errors.As(err, &e) || e.Code != code || e.Status != status {
			t.Errorf("status %d: %+v; want code %s", status, err, code)
		}
	}
}

type fakeWS struct {
	*httptest.Server
	mu        sync.Mutex
	headers   []http.Header
	received  [][]byte
	replies   func(conn *websocket.Conn, msg []byte)
	handshake http.Header
}

func newFakeWS(t *testing.T) *fakeWS {
	f := &fakeWS{}
	f.Server = httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.headers = append(f.headers, r.Header.Clone())
		f.mu.Unlock()
		for k, v := range f.handshake {
			w.Header()[k] = v
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			_, msg, err := c.Read(context.Background())
			if err != nil {
				return
			}
			f.mu.Lock()
			f.received = append(f.received, msg)
			replies := f.replies
			f.mu.Unlock()
			if replies != nil {
				replies(c, msg)
			}
		}
	})))
	t.Cleanup(f.Close)
	return f
}

type collected struct{ events []llm.Event }

func (c *collected) Send(ev llm.Event) error {
	c.events = append(c.events, ev)
	return nil
}

func wsSessionFor(t *testing.T, f *fakeWS, cred *protocol.Credential) (*wsSession, protocol.Account) {
	t.Helper()
	acct := protocol.Account{ID: "a", Settings: json.RawMessage(`{"websockets":true,"base_url":"` + f.URL + `"}`), Credential: cred}
	s, err := openSession(context.Background(), sdk.SessionCall{Format: protocol.SessionOpenAIResponses, Account: acct})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s.(*wsSession), acct
}

func wsRequest(t *testing.T, body string) llm.Request {
	t.Helper()
	req, err := openairesponses.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestSubscriptionSocketHandshake(t *testing.T) {
	f := newFakeWS(t)
	cred := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-test", Data: json.RawMessage(`{"account_id":"chatgpt-acct"}`)}
	s, acct := wsSessionFor(t, f, cred)
	a, err := accountOf(cred)
	if err != nil {
		t.Fatal(err)
	}
	req := wsRequest(t, `{"model":"gpt-test","prompt_cache_key":"cache-1","input":[]}`)
	ur, err := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	h := f.headers[0]
	f.mu.Unlock()
	for name, want := range map[string]string{
		"Authorization":        "Bearer access-test",
		"Openai-Beta":          openAIBeta,
		"Chatgpt-Account-Id":   "chatgpt-acct",
		"X-Codex-Routing-Hint": "model=gpt-test",
		"Session_id":           "cache-1",
		"Conversation_id":      "cache-1",
		"Accept-Encoding":      "",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestSocketHandshakeCarriesSubAgentAndExclusionHeaders(t *testing.T) {
	for _, tc := range []struct {
		name string
		cred *protocol.Credential
		sent bool
	}{
		{"subscription", &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-test", Data: json.RawMessage(`{"account_id":"chatgpt-acct"}`)}, true},
		{"SIWC", siwcCred("siwc-access", "siwc-refresh"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeWS(t)
			s, acct := wsSessionFor(t, f, tc.cred)
			a, err := accountOf(tc.cred)
			if err != nil {
				t.Fatal(err)
			}
			req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
			req.Native.Headers = subAgentHeaders()
			ur, err := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{}); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			h := f.headers[0]
			f.mu.Unlock()
			for name, value := range subAgentHeaders() {
				want := ""
				if tc.sent {
					want = value
				}
				if got := h.Get(name); got != want {
					t.Errorf("%s: %q, want %q", name, got, want)
				}
			}
		})
	}
}

func TestContinuationWithoutSocket(t *testing.T) {
	f := newFakeWS(t)
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	req := wsRequest(t, `{"model":"gpt-test","previous_response_id":"resp_1","input":[]}`)
	var e *llm.Error
	if err := s.Turn(context.Background(), sdk.Call{Account: acct, Request: req}, nil); !errors.As(err, &e) ||
		e.ProviderCode != openairesponses.CodePreviousResponseNotFound {
		t.Fatalf("turn: %v; want previous_response_not_found", err)
	}
	f.mu.Lock()
	n := len(f.headers)
	f.mu.Unlock()
	if n != 0 {
		t.Errorf("the upstream got %d handshakes, want none", n)
	}
}

func silentSocketTurn(t *testing.T, f *fakeWS) (*wsSession, error) {
	t.Helper()
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	a, _ := accountOf(acct.Credential)
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, err := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	turn := make(chan struct{})
	c.mu.Lock()
	c.turn = turn
	c.mu.Unlock()
	defer close(turn)
	if err := c.c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	return s, s.relay(context.Background(), c, &collected{}, newRepairs())
}

func TestSocketSilentBeforeItsFirstFrameTimesOutRetrySafe(t *testing.T) {
	oldFirst, oldIdle := wsFirstFrameTimeout, wsIdleTimeout
	wsFirstFrameTimeout, wsIdleTimeout = 100*time.Millisecond, time.Minute
	t.Cleanup(func() { wsFirstFrameTimeout, wsIdleTimeout = oldFirst, oldIdle })
	start := time.Now()
	s, err := silentSocketTurn(t, newFakeWS(t))
	if took := time.Since(start); !sdk.Retryable(err) || took > 10*time.Second {
		t.Fatalf("relay after %v: %v; want a retry-safe timeout at the first-frame limit, not the idle limit", took, err)
	}
	if s.current() != nil {
		t.Error("the session kept the silent socket")
	}
}

func TestSilentUpstreamAfterItsFirstFrameIsLost(t *testing.T) {
	oldFirst, oldIdle := wsFirstFrameTimeout, wsIdleTimeout
	wsFirstFrameTimeout, wsIdleTimeout = 100*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { wsFirstFrameTimeout, wsIdleTimeout = oldFirst, oldIdle })
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		_ = c.Write(context.Background(), websocket.MessageText,
			[]byte(`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-test","output":[]}}`))
	}
	s, err := silentSocketTurn(t, f)
	var e *llm.Error
	if !errors.As(err, &e) || e.ProviderCode != openairesponses.CodeUpstreamWebsocketLost || e.Scope != llm.ScopeRequest || sdk.Retryable(err) {
		t.Fatalf("relay: %+v; want upstream_websocket_lost on the request once the upstream had answered, which puts no cooldown on the account", err)
	}
	if s.current() != nil {
		t.Error("the session kept the silent socket")
	}
}

type cuttableConn struct {
	net.Conn
	cut *atomic.Bool
}

func (c cuttableConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.cut.Load() {
		return 0, &net.OpError{Op: "read", Net: "tcp", Err: syscall.ETIMEDOUT}
	}
	return n, err
}

func TestSocketOnADeadPathIsRetrySafeOnlyBeforeItsFirstFrame(t *testing.T) {
	for _, answered := range []bool{false, true} {
		t.Run(fmt.Sprintf("answered=%v", answered), func(t *testing.T) {
			cut := &atomic.Bool{}
			old := wsClient
			wsClient = sdk.NewClient(sdk.TuneTransport(func(tr *http.Transport) {
				dial := tr.DialContext
				tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					c, err := dial(ctx, network, addr)
					return cuttableConn{c, cut}, err
				}
			}))
			t.Cleanup(func() { wsClient = old })
			f := newFakeWS(t)
			f.replies = func(c *websocket.Conn, _ []byte) {
				if answered {
					_ = c.Write(context.Background(), websocket.MessageText,
						[]byte(`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-test","output":[]}}`))
					time.Sleep(200 * time.Millisecond)
				}
				cut.Store(true)
				_ = c.CloseNow()
			}
			s, err := silentSocketTurn(t, f)
			var e *llm.Error
			lost := errors.As(err, &e) && e.ProviderCode == openairesponses.CodeUpstreamWebsocketLost
			if sdk.Retryable(err) == answered || lost != answered {
				t.Fatalf("relay: %v; want it retry-safe before a frame and upstream_websocket_lost after one", err)
			}
			if s.current() != nil {
				t.Error("the session kept the dead socket")
			}
		})
	}
}

type deadUploads struct {
	dead    atomic.Bool
	write   func(*deadUploadConn) error
	readErr error
}

type deadUploadConn struct {
	net.Conn
	*deadUploads
	got    chan struct{}
	close  sync.Once
	closed chan struct{}
}

func (c *deadUploadConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	switch {
	case !c.dead.Load() || errors.Is(err, net.ErrClosed):
	case err != nil:
		return 0, c.readErr
	default:
		c.got <- struct{}{}
	}
	return n, err
}

func (c *deadUploadConn) Write(p []byte) (int, error) {
	if !c.dead.Load() {
		return c.Conn.Write(p)
	}
	return 0, c.write(c)
}

func (c *deadUploadConn) Close() error {
	c.close.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func timedOutIn(op string) error {
	return &net.OpError{Op: op, Net: "tcp", Err: syscall.ETIMEDOUT}
}

type uploadDeath struct {
	name     string
	readErr  error
	write    func(*deadUploadConn) error
	answered bool
}

var uploadDeaths = []uploadDeath{
	{name: "the reader is told", readErr: timedOutIn("read"), write: func(c *deadUploadConn) error {
		_ = c.SetReadDeadline(time.Now())
		<-c.closed
		return net.ErrClosed
	}},
	{name: "the reader is told after the write failed", readErr: timedOutIn("read"), write: func(c *deadUploadConn) error {
		_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		return &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}
	}},
	{name: "the writer is told after the read ended", readErr: io.EOF, write: func(c *deadUploadConn) error {
		_ = c.SetReadDeadline(time.Now())
		<-c.closed
		return timedOutIn("write")
	}},
	{name: "the upstream had answered", readErr: timedOutIn("read"), answered: true, write: func(c *deadUploadConn) error {
		<-c.got
		time.Sleep(100 * time.Millisecond)
		return timedOutIn("write")
	}},
}

func (d uploadDeath) begin(uploads *deadUploads, upstream *websocket.Conn) {
	uploads.readErr = d.readErr
	uploads.write = func(c *deadUploadConn) error {
		if d.answered {
			_ = upstream.Write(context.Background(), websocket.MessageText, []byte(rateLimitsFrame))
		}
		return d.write(c)
	}
	uploads.dead.Store(true)
}

func dieDuringUploads(t *testing.T) *deadUploads {
	t.Helper()
	uploads := &deadUploads{}
	old := wsClient
	wsClient = newWSClient(func(tr *http.Transport) {
		dial := tr.DialContext
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &deadUploadConn{Conn: c, deadUploads: uploads, got: make(chan struct{}, 1), closed: make(chan struct{})}, nil
		}
	})
	t.Cleanup(func() { wsClient = old })
	return uploads
}

func TestSocketThatDiesDuringTheUploadIsRetrySafeOnlyWithoutAnAnswer(t *testing.T) {
	for _, death := range uploadDeaths {
		t.Run(death.name, func(t *testing.T) {
			uploads := dieDuringUploads(t)
			upstream := make(chan *websocket.Conn, 1)
			f := newFakeWS(t)
			f.replies = func(c *websocket.Conn, _ []byte) { upstream <- c }
			s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
			a, _ := accountOf(acct.Credential)
			call := sdk.Call{Account: acct, Request: wsRequest(t, `{"model":"gpt-test","input":[]}`)}
			ur, err := buildRequest(call.Request, acct.ID, settingsOf(t, acct), a, true)
			if err != nil {
				t.Fatal(err)
			}
			socket, err := s.dial(context.Background(), call.Request, ur, settingsOf(t, acct), a, &sdk.Stream{})
			if err != nil {
				t.Fatal(err)
			}
			if err := socket.c.Write(context.Background(), websocket.MessageText, []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
			death.begin(uploads, <-upstream)
			err = s.Turn(context.Background(), call, &sdk.Stream{})
			var e *llm.Error
			lost := errors.As(err, &e) && e.ProviderCode == openairesponses.CodeUpstreamWebsocketLost
			if sdk.Retryable(err) == death.answered || lost != death.answered {
				t.Errorf("the turn ended with %v; want it retry-safe without an answer and upstream_websocket_lost after one", err)
			}
			if s.current() != nil {
				t.Error("the session kept the dead socket")
			}
		})
	}
}

func TestFailedWriteWaitsNoLongerThanItsTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	c := &wsConn{msgs: make(chan []byte), ended: make(chan struct{})}
	if err := c.refusedWrite(ctx, net.ErrClosed, time.Now()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a failed write whose reader never ends gave %v, want the turn's own end", err)
	}
}

func TestSocketOverTLSKeepsItsTimeout(t *testing.T) {
	srv := httptest.NewTLSServer(newFakeWS(t).Config.Handler)
	t.Cleanup(srv.Close)
	old := wsClient
	wsClient = newWSClient(func(tr *http.Transport) {
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	})
	t.Cleanup(func() { wsClient = old })
	s, acct := wsSessionFor(t, &fakeWS{Server: srv}, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	a, _ := accountOf(acct.Credential)
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, err := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	if c.keeper == nil {
		t.Fatal("the socket cannot see its connection's timeout")
	}
	_ = c.keeper.keep(timedOutIn("write"))
	if err := c.timeoutOr(net.ErrClosed); !errors.Is(err, syscall.ETIMEDOUT) {
		t.Errorf("a timeout of the connection was reported as %v", err)
	}
}

func TestTimeoutIsKeptUnderEveryLayerOfTLS(t *testing.T) {
	keeper := &timeoutKeeper{}
	c := net.Conn(keeper)
	for layers := range 3 {
		if got := keeperOf(c); got != keeper {
			t.Errorf("under %d layers of TLS the keeper was not found; an https:// proxy adds one", layers)
		}
		c = tls.Client(c, nil)
	}
	if got := keeperOf(tls.Client(&net.TCPConn{}, nil)); got != nil {
		t.Errorf("a connection without a keeper gave %v", got)
	}
}

func TestSocketThatNeverOpensIsRetrySafe(t *testing.T) {
	old := wsDialTimeout
	wsDialTimeout = 100 * time.Millisecond
	t.Cleanup(func() { wsDialTimeout = old })
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	s, acct := wsSessionFor(t, &fakeWS{Server: srv}, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	err := s.Turn(context.Background(), sdk.Call{Account: acct, Request: wsRequest(t, `{"model":"gpt-test","input":[]}`)}, &sdk.Stream{})
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUnavailable || !e.Retryable {
		t.Errorf("the turn ended with %v; want a retryable unavailable, as the turn was never sent", err)
	}
}

func TestRelayEvents(t *testing.T) {
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		for _, m := range []string{
			`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-test","output":[]}}`,
			`{"type":"response.completed","sequence_number":1,"response":{"id":"resp_1","object":"response","status":"completed","model":"gpt-test","output":[]}}`,
		} {
			_ = c.Write(context.Background(), websocket.MessageText, []byte(m))
		}
	}
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	a, _ := accountOf(acct.Credential)
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, _ := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	c, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	turn := make(chan struct{})
	c.mu.Lock()
	c.turn = turn
	c.mu.Unlock()
	defer close(turn)
	if err := c.c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	out := &collected{}
	if err := s.relay(context.Background(), c, out, newRepairs()); err != nil {
		t.Fatal(err)
	}
	if len(out.events) < 2 || out.events[0].Type != llm.EventResponseStart || out.events[0].Response.ID != "resp_1" ||
		!out.events[len(out.events)-1].Terminal() {
		t.Fatalf("events %+v; want resp_1's start through its end", out.events)
	}
}

func TestSessionRelayEmptyIncomplete(t *testing.T) {
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		for _, m := range []string{
			`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-test","output":[]}}`,
			incompleteZero,
		} {
			_ = c.Write(context.Background(), websocket.MessageText, []byte(m))
		}
	}
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	a, _ := accountOf(acct.Credential)
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, _ := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	c, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	turn := make(chan struct{})
	c.mu.Lock()
	c.turn = turn
	c.mu.Unlock()
	defer close(turn)
	if err := c.c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	out := &collected{}
	err = s.relay(context.Background(), c, out, newRepairs())
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || e.Retryable {
		t.Fatalf("relay: %v; want the empty incomplete error", err)
	}
	for _, ev := range out.events {
		if ev.Terminal() {
			t.Errorf("sent the terminal event %+v", ev)
		}
	}
}

func wsFrameError(t *testing.T, data string) *llm.Error {
	t.Helper()
	_, err := openairesponses.NewStreamDecoder().Decode([]byte(data))
	if err == nil {
		t.Fatalf("%s decoded without an error", data)
	}
	var e *llm.Error
	if !errors.As(frameError([]byte(data), classify(err, "", false, ""), "", false), &e) {
		t.Fatalf("%s: %v is not an llm.Error", data, err)
	}
	return e
}

func TestFrameErrorFollowsStatus(t *testing.T) {
	for _, c := range []struct {
		data       string
		code       string
		status     int
		retryable  bool
		retryAfter int64
	}{
		{`{"type":"error","status":401,"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"bad key"}}`, llm.CodeAuth, 401, true, 0},
		{`{"type":"error","status":401,"error":{"type":"server_error","message":"no"}}`, llm.CodeAuth, 401, true, 0},
		{`{"type":"error","status":429,"body":{"error":{"type":"usage_limit_reached","message":"limit","resets_in_seconds":3600}}}`, llm.CodeQuota, 429, true, 3600000},
		{`{"type":"error","status":400,"error":{"type":"invalid_request_error","message":"bad input"}}`, llm.CodeInvalidRequest, 400, false, 0},
		{`{"type":"error","status":429,"headers":{"Retry-After":"20"},"error":{"type":"rate_limit_error","code":"turn_rate_limit_exceeded","message":"Codex is at capacity"}}`, llm.CodeRateLimit, 429, true, 20000},
		{`{"type":"error","status":503,"body":{"error":{"code":"model_at_capacity","message":"busy"}}}`, llm.CodeRateLimit, 429, true, 0},
		{`{"type":"error","status":429,"error":{"type":"invalid_request_error","code":"websocket_connection_limit_reached","message":"Responses websocket connection limit reached (60 minutes)."}}`, llm.CodeRateLimit, 429, true, 0},
		{`{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"websocket_connection_limit_reached","message":"Responses websocket connection limit reached (60 minutes)."}}`, llm.CodeInvalidRequest, 400, false, 0},
	} {
		e := wsFrameError(t, c.data)
		if e.Code != c.code || e.Status != c.status || e.Retryable != c.retryable || e.RetryAfterMS != c.retryAfter {
			t.Errorf("%s: code %s, status %d, retryable %v, retry after %d ms; want %s, %d, %v, %d",
				c.data, e.Code, e.Status, e.Retryable, e.RetryAfterMS, c.code, c.status, c.retryable, c.retryAfter)
		}
	}
}

func TestFrameErrorCapacityScope(t *testing.T) {
	for _, data := range []string{
		`{"type":"error","status":429,"error":{"type":"rate_limit_error","code":"turn_rate_limit_exceeded","message":"Codex is at capacity"}}`,
		`{"type":"error","status":429,"body":{"error":{"type":"rate_limit_error","code":"turn_rate_limit_exceeded","message":"Codex is at capacity"}}}`,
	} {
		e := wsFrameError(t, data)
		if e.Scope != llm.ScopeModel || e.ProviderCode != "turn_rate_limit_exceeded" || e.Message != "Codex is at capacity" {
			t.Errorf("%s: scope %q, provider code %q, message %q; want the model, turn_rate_limit_exceeded, Codex is at capacity",
				data, e.Scope, e.ProviderCode, e.Message)
		}
	}
}

func TestSessionRelayFailedFirstMessage(t *testing.T) {
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		_ = c.Write(context.Background(), websocket.MessageText, []byte(usageLimitFailedFirst))
	}
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	a, _ := accountOf(acct.Credential)
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, _ := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	c, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	turn := make(chan struct{})
	c.mu.Lock()
	c.turn = turn
	c.mu.Unlock()
	defer close(turn)
	if err := c.c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	out := &collected{}
	err = s.relay(context.Background(), c, out, newRepairs())
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeQuota || e.Status != http.StatusTooManyRequests || e.Scope != llm.ScopeCredential || e.RetryAfterMS != 7_200_000 {
		t.Fatalf("relay: %+v; want the usage limit's 429 quota error on the credential, retry after 7200000 ms", err)
	}
	if len(out.events) != 0 {
		t.Errorf("sent %+v before the failure", out.events)
	}
}

func TestSessionRelayFailedWithStatus(t *testing.T) {
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.failed","status":429,"response":{"id":"r","status":"failed","output":[],`+
			`"error":{"type":"usage_limit_reached","code":"usage_limit_reached","message":"limit","resets_in_seconds":60}}}`))
	}
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	a, _ := accountOf(acct.Credential)
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, _ := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	c, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	turn := make(chan struct{})
	c.mu.Lock()
	c.turn = turn
	c.mu.Unlock()
	defer close(turn)
	if err := c.c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	err = s.relay(context.Background(), c, &collected{}, newRepairs())
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeQuota || e.Scope != llm.ScopeCredential || e.RetryAfterMS != 60_000 {
		t.Fatalf("relay: %+v; want the usage limit's quota error on the credential, retry after 60000 ms", err)
	}
}

func TestSocketOfAGatewayKeyOpensAtTheGateway(t *testing.T) {
	f := newFakeWS(t)
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-gw"}
	sdk.BindKeyAddress(cred, f.URL)
	acct := protocol.Account{ID: "a", Settings: json.RawMessage(`{"websockets":true}`), Credential: cred}
	opened, err := openSession(context.Background(), sdk.SessionCall{Format: protocol.SessionOpenAIResponses, Account: acct})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opened.Close)
	s := opened.(*wsSession)
	_, _, a, err := accountFor(context.Background(), acct)
	if err != nil {
		t.Fatal(err)
	}
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, err := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{}); err != nil {
		t.Fatalf("a gateway key's socket: %v, want it opened at the gateway", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.headers) != 1 || f.headers[0].Get("Authorization") != "Bearer sk-gw" {
		t.Errorf("the gateway saw %d handshakes, want 1 with the key", len(f.headers))
	}
}

func TestSocketTurnWithANewGatewayKeyDialsTheNewAddress(t *testing.T) {
	old, gateway := newFakeWS(t), newFakeWS(t)
	gateway.replies = func(c *websocket.Conn, _ []byte) {
		_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.failed","status":429,"response":{"id":"r","status":"failed","output":[],`+
			`"error":{"type":"usage_limit_reached","code":"usage_limit_reached","message":"served by the new gateway","resets_in_seconds":60}}}`))
	}
	oldKey := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-old"}
	sdk.BindKeyAddress(oldKey, old.URL)
	opened, err := openSession(context.Background(), sdk.SessionCall{Format: protocol.SessionOpenAIResponses,
		Account: protocol.Account{ID: "a", Settings: json.RawMessage(`{"websockets":true,"base_url":"` + old.URL + `"}`), Credential: oldKey}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opened.Close)
	newKey := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-new"}
	sdk.BindKeyAddress(newKey, gateway.URL)
	turn := protocol.Account{ID: "a", Settings: json.RawMessage(`{"websockets":true,"base_url":"` + gateway.URL + `"}`), Credential: newKey}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = opened.Turn(ctx, sdk.Call{Account: turn, Request: wsRequest(t, `{"model":"gpt-test","input":[]}`)}, &sdk.Stream{})
	if e := asLLMError(t, err); e.Code != llm.CodeQuota || !strings.Contains(e.Message, "served by the new gateway") {
		t.Errorf("a turn after a sign-in at a new gateway ended %+v, want the new gateway's answer", e)
	}
	old.mu.Lock()
	if len(old.headers) != 0 {
		t.Errorf("the session's old address got %d handshakes with %q, want none", len(old.headers), old.headers[0].Get("Authorization"))
	}
	old.mu.Unlock()
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	if len(gateway.headers) != 1 || gateway.headers[0].Get("Authorization") != "Bearer sk-new" {
		t.Errorf("the new gateway got %d handshakes, want 1 with the new key", len(gateway.headers))
	}
}

func settingsOf(t *testing.T, acct protocol.Account) settings {
	t.Helper()
	s, err := readSettings(acct.Settings)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSocketDialTakesTheBaseURLSchemeInAnyCase(t *testing.T) {
	f := newFakeWS(t)
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}
	acct := protocol.Account{ID: "a", Settings: json.RawMessage(`{"websockets":true,"base_url":"HtTp://` + strings.TrimPrefix(f.URL, "http://") + `"}`), Credential: cred}
	opened, err := openSession(context.Background(), sdk.SessionCall{Format: protocol.SessionOpenAIResponses, Account: acct})
	if err != nil {
		t.Fatal(err)
	}
	s := opened.(*wsSession)
	t.Cleanup(s.Close)
	a, err := accountOf(cred)
	if err != nil {
		t.Fatal(err)
	}
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, err := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{}); err != nil {
		t.Fatal(err)
	}
}

func TestSessionRelayMarksAPromptTooLong(t *testing.T) {
	for _, frame := range []string{
		`{"type":"response.failed","response":{"id":"r","status":"failed","output":[],"error":{"message":"Input tokens exceed the configured limit of 272000 tokens."}}}`,
		`{"type":"error","status":400,"error":{"type":"invalid_request_error","message":"Input tokens exceed the configured limit of 272000 tokens."}}`,
	} {
		f := newFakeWS(t)
		f.replies = func(c *websocket.Conn, _ []byte) {
			_ = c.Write(context.Background(), websocket.MessageText, []byte(frame))
		}
		s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
		a, _ := accountOf(acct.Credential)
		req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
		ur, _ := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
		c, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
		if err != nil {
			t.Fatal(err)
		}
		turn := make(chan struct{})
		c.mu.Lock()
		c.turn = turn
		c.mu.Unlock()
		if err := c.c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
			t.Fatal(err)
		}
		err = s.relay(context.Background(), c, &collected{}, newRepairs())
		close(turn)
		var e *llm.Error
		if !errors.As(err, &e) || e.ProviderCode != llm.ProviderContextLengthExceeded || e.Status != http.StatusBadRequest || e.Scope != llm.ScopeRequest || e.Retryable {
			t.Errorf("relay of %s: %+v; want a request-scoped 400 context_length_exceeded", frame, err)
		}
	}
}

func TestBootstrapReleasesAServerToolAtOnce(t *testing.T) {
	out := &collected{}
	b := holdBootstrap(out)
	created := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "resp_1"}}
	progress := llm.Event{Type: llm.EventNative, Raw: json.RawMessage(`{"type":"response.in_progress","response":{"id":"resp_1"}}`)}
	search := llm.Event{Type: llm.EventNative, Raw: json.RawMessage(`{"type":"response.output_item.added","output_index":0,"item":{"type":"web_search_call","id":"ws_1","status":"in_progress"}}`)}
	for _, ev := range []llm.Event{created, progress} {
		if err := b.Send(ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(out.events) != 0 {
		t.Fatalf("sent %+v before any content; want the start and progress held", out.events)
	}
	if err := b.Send(search); err != nil {
		t.Fatal(err)
	}
	if len(out.events) != 3 {
		t.Fatalf("sent %d events after a web search began; want the start, the progress and the search at once", len(out.events))
	}
	overloaded := &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Raw: json.RawMessage(`{"error":{"code":"server_is_overloaded","message":"busy"}}`)}
	var e *llm.Error
	if err := b.end(overloaded); !errors.As(err, &e) || e.Retryable {
		t.Errorf("end after the search went out: %+v; want the overload, not retryable", err)
	}
}

func TestSocketSilentBeforeItsFirstFrameNamesTheIdleLimitWhenHeaderIsOff(t *testing.T) {
	oldFirst, oldIdle := wsFirstFrameTimeout, wsIdleTimeout
	wsFirstFrameTimeout, wsIdleTimeout = 0, 100*time.Millisecond
	t.Cleanup(func() { wsFirstFrameTimeout, wsIdleTimeout = oldFirst, oldIdle })
	_, err := silentSocketTurn(t, newFakeWS(t))
	if !sdk.Retryable(err) || !strings.Contains(err.Error(), "idle") {
		t.Fatalf("relay: %v; want a retry-safe idle timeout, since header_ms is off", err)
	}
}

func TestSocketTurnLeavesOutReasoningOfAnotherAccount(t *testing.T) {
	const refusal = `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"invalid_encrypted_content","message":"The encrypted content could not be verified."}}`
	manifest := exttest.Local(t)
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	const continuing = `{"model":"gpt-6.1-sol","previous_response_id":"resp_0","input":[{"type":"reasoning","id":"rs_other","summary":[],"encrypted_content":"gAAAAAforeign"}]}`
	for _, tc := range []struct {
		name, body, policy string
		opening            string
		always             bool
		sent               int
		answered           bool
	}{
		{name: "whole conversation", body: replayBody, sent: 2, answered: true},
		{name: "refused without it too", body: replayBody, always: true, sent: 2},
		{name: "no reasoning to leave out", body: `{"model":"gpt-6.1-sol","input":[{"role":"user","content":"hi"}]}`, always: true, sent: 1},
		{name: "drop policy reject", body: replayBody, policy: llm.DropReject, sent: 1},
		{name: "refused after the usage frame", body: replayBody, opening: `{"type":"codex.rate_limits","rate_limits":{}}`, sent: 2, answered: true},
		{name: "continuation", body: continuing, sent: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeWS(t)
			f.replies = func(c *websocket.Conn, msg []byte) {
				var body map[string]any
				_ = json.Unmarshal(msg, &body)
				frames := []string{`{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`,
					`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`}
				if tc.always || hasReasoning(body) {
					frames = []string{refusal}
					if tc.opening != "" {
						frames = []string{tc.opening, refusal}
					}
				}
				for _, frame := range frames {
					_ = c.Write(context.Background(), websocket.MessageText, []byte(frame))
				}
			}
			acct := protocol.Account{ID: "a", Settings: json.RawMessage(`{"websockets":true,"base_url":"` + f.URL + `"}`), Credential: subscription("tok", "")}
			s, e := ext.OpenSession(context.Background(), acct, protocol.SessionInfo{Format: protocol.SessionOpenAIResponses})
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			turn := func(body string) llm.Event {
				req := wsRequest(t, body)
				req.DropPolicy = tc.policy
				stream := s.Turn(context.Background(), acct, req)
				defer stream.Close()
				for {
					if ev := stream.Next(); ev.Terminal() {
						return ev
					}
				}
			}
			if tc.body == continuing {
				if ev := turn(`{"model":"gpt-6.1-sol","input":[{"role":"user","content":"hi"}]}`); ev.Type != llm.EventFinish {
					t.Fatalf("the first turn ended with %+v", ev.Error)
				}
			}
			if ev := turn(tc.body); tc.answered != (ev.Type == llm.EventFinish) {
				t.Errorf("the turn ended with %s %+v, want it answered: %v", ev.Type, ev.Error, tc.answered)
			}
			if tc.answered {
				if ev := turn(tc.body); ev.Type != llm.EventFinish {
					t.Errorf("the next turn ended with %+v", ev.Error)
				}
				tc.sent++
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.received) != tc.sent {
				t.Fatalf("the upstream got %d messages, want %d", len(f.received), tc.sent)
			}
			var last map[string]any
			_ = json.Unmarshal(f.received[len(f.received)-1], &last)
			if last["type"] != "response.create" || (tc.answered && (hasReasoning(last) || len(last["input"].([]any)) != 3)) {
				t.Errorf("the last message is %v; want a response.create with the three items that are not reasoning", last)
			}
		})
	}
}

func TestSocketHeartbeatsDoNotKeepATurnOpen(t *testing.T) {
	oldIdle := wsIdleTimeout
	wsIdleTimeout = 120 * time.Millisecond
	t.Cleanup(func() { wsIdleTimeout = oldIdle })
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		for range 50 {
			if err := c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"keepalive"}`)); err != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	s, err := silentSocketTurn(t, f)
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeExtensionTimeout || e.Status != http.StatusGatewayTimeout || e.Retryable || !strings.Contains(e.Message, "no progress") || s.current() != nil {
		t.Fatalf("relay: %v, want a non-retryable progress timeout and a dropped socket", err)
	}
}
