package sdk

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type droppingServer struct {
	*httptest.Server
	mu       sync.Mutex
	served   map[string]bool
	drop     func(w http.ResponseWriter, r *http.Request)
	dropNew  bool
	warming  sync.WaitGroup
	arrivals int
	bodies   []string
	headers  []http.Header
}

func reset(w http.ResponseWriter, _ *http.Request) {
	c, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(err)
	}
	if t, ok := c.(interface{ NetConn() net.Conn }); ok {
		c = t.NetConn()
	}
	_ = c.(*net.TCPConn).SetLinger(0)
	c.Close()
}

func newDroppingServer(t *testing.T) *droppingServer {
	t.Helper()
	s := &droppingServer{served: map[string]bool{}, drop: reset}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/warm" {
			s.warming.Done()
			s.warming.Wait()
			s.mu.Lock()
			s.served[r.RemoteAddr] = true
			s.mu.Unlock()
			_, _ = io.WriteString(w, "warm")
			return
		}
		s.mu.Lock()
		s.arrivals++
		dead := s.served[r.RemoteAddr] || s.dropNew
		s.mu.Unlock()
		if dead {
			s.drop(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.bodies = append(s.bodies, string(b))
		s.headers = append(s.headers, r.Header.Clone())
		s.mu.Unlock()
		_, _ = io.WriteString(w, "answered")
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *droppingServer) client(t *testing.T, conns int) *http.Client {
	t.Helper()
	base := &http.Transport{MaxIdleConns: 100}
	if s.TLS != nil {
		base = s.Client().Transport.(*http.Transport).Clone()
	}
	t.Cleanup(base.CloseIdleConnections)
	c := &http.Client{Transport: Upstream(base)}
	s.warm(t, c, context.Background(), conns)
	return c
}

func (s *droppingServer) warm(t *testing.T, c *http.Client, ctx context.Context, conns int) {
	t.Helper()
	s.warming.Add(conns)
	var done sync.WaitGroup
	for range conns {
		done.Go(func() {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/warm", nil)
			resp, err := c.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		})
	}
	done.Wait()
	letConnectionsGoIdle()
}

func letConnectionsGoIdle() { time.Sleep(100 * time.Millisecond) }

func (s *droppingServer) sent() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.arrivals
}

func opCtx(op, format string) context.Context {
	return context.WithValue(context.Background(), upstreamInfoKey{}, Info{Operation: op, Format: format})
}

func send(ctx context.Context, c *http.Client, url, body string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	return do(c, req)
}

func do(c *http.Client, req *http.Request) (string, error) {
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func TestModelRequestOnADroppedConnectionIsSentOnceMore(t *testing.T) {
	for _, tls := range []bool{false, true} {
		for name, size := range map[string]int{"small": 10, "large": 4 << 20} {
			for _, idle := range []int{1, 5} {
				t.Run(name+map[bool]string{true: " over TLS"}[tls]+map[int]string{5: " with five dropped connections"}[idle], func(t *testing.T) {
					s := newDroppingServer(t)
					if tls {
						s.StartTLS()
					} else {
						s.Start()
					}
					body := strings.Repeat("x", size)
					got, err := send(opCtx(protocol.OpGenerate, ""), s.client(t, idle), s.URL, body)
					if err != nil || got != "answered" {
						t.Fatalf("reply %q, error %v; want it answered on a new connection", got, err)
					}
					if s.sent() != 2 || len(s.bodies) != 1 || s.bodies[0] != body {
						t.Errorf("the server got the request %d times and answered %d; want 2 sends, the second with the whole body", s.sent(), len(s.bodies))
					}
				})
			}
		}
	}
}

func TestWhichCallsAreSentOnceMore(t *testing.T) {
	for _, c := range []struct {
		op, format string
		want       int
	}{
		{protocol.OpGenerate, llm.FormatOpenAIChat, 2},
		{protocol.OpCountTokens, "", 2},
		{protocol.TypeSessionTurn, "", 2},
		{protocol.OpEndpoint, llm.FormatOpenAIResponsesCompact, 2},
		{protocol.OpEndpoint, llm.FormatOpenAIEmbeddings, 2},
		{protocol.OpEndpoint, "openai.images.generations", 1},
		{protocol.OpEndpoint, "xai.videos.generations", 1},
		{protocol.OpEndpoint, "openai.rest", 1},
		{protocol.OpEndpoint, "gemini.rest", 1},
		{protocol.OpEndpoint, "gemini.interactions", 1},
		{protocol.OpLogin, "", 1},
		{protocol.OpRefresh, "", 1},
		{protocol.OpUseReset, "", 1},
		{"", "", 1},
	} {
		t.Run(c.op+" "+c.format, func(t *testing.T) {
			s := newDroppingServer(t)
			s.Start()
			_, err := send(opCtx(c.op, c.format), s.client(t, 1), s.URL, "{}")
			if s.sent() != c.want || (err == nil) != (c.want == 2) {
				t.Errorf("sent %d times, error %v; want %d sends", s.sent(), err, c.want)
			}
		})
	}
}

func TestRequestThatMustNotBeSentAgainIsNot(t *testing.T) {
	t.Run("tracked", func(t *testing.T) {
		s := newDroppingServer(t)
		s.dropNew = true
		s.Start()
		req, sent := TrackSend(post(t, s.URL).WithContext(opCtx(protocol.OpGenerate, "")))
		if _, err := do(s.client(t, 1), req); err == nil || !sent() || s.sent() != 1 {
			t.Errorf("error %v, sent %v, %d sends; want one failed send", err, sent(), s.sent())
		}
	})
	t.Run("on a new connection", func(t *testing.T) {
		s := newDroppingServer(t)
		s.dropNew = true
		s.Start()
		if _, err := send(opCtx(protocol.OpGenerate, ""), s.client(t, 0), s.URL, "{}"); err == nil || s.sent() != 1 {
			t.Errorf("error %v, %d sends; want one failed send", err, s.sent())
		}
	})
	t.Run("without GetBody", func(t *testing.T) {
		s := newDroppingServer(t)
		s.Start()
		req, _ := http.NewRequestWithContext(opCtx(protocol.OpGenerate, ""), http.MethodPost, s.URL, io.MultiReader(strings.NewReader("{}")))
		if _, err := do(s.client(t, 1), req); err == nil || s.sent() != 1 {
			t.Errorf("error %v, %d sends; want one failed send", err, s.sent())
		}
	})
	t.Run("after a reply byte", func(t *testing.T) {
		s := newDroppingServer(t)
		s.drop = func(w http.ResponseWriter, _ *http.Request) {
			c, _, _ := http.NewResponseController(w).Hijack()
			_, _ = c.Write([]byte("HTTP/1.1 2"))
			c.Close()
		}
		s.Start()
		if _, err := send(opCtx(protocol.OpGenerate, ""), s.client(t, 1), s.URL, "{}"); err == nil || s.sent() != 1 {
			t.Errorf("error %v, %d sends; want one failed send", err, s.sent())
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		s := newDroppingServer(t)
		ctx, cancel := context.WithCancel(opCtx(protocol.OpGenerate, ""))
		s.drop = func(_ http.ResponseWriter, r *http.Request) {
			cancel()
			<-r.Context().Done()
		}
		s.Start()
		if _, err := send(ctx, s.client(t, 1), s.URL, ""); !errors.Is(err, context.Canceled) || s.sent() != 1 {
			t.Errorf("error %v, %d sends; want one cancelled send", err, s.sent())
		}
	})
	t.Run("past its header limit", func(t *testing.T) {
		captureTimeoutLogs(t)
		s := newDroppingServer(t)
		s.drop = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
		s.Start()
		ctx := context.WithValue(context.Background(), upstreamInfoKey{}, Info{Operation: protocol.OpGenerate, Stream: true,
			Timeouts: &protocol.Timeouts{HeaderMS: msPtr(100)}})
		if _, err := send(ctx, s.client(t, 1), s.URL, ""); !Retryable(err) || s.sent() != 1 {
			t.Errorf("error %v, %d sends; want one send cut by the header limit", err, s.sent())
		}
	})
	t.Run("after an HTTP/2 stream reset", func(t *testing.T) {
		s := newDroppingServer(t)
		s.drop = func(_ http.ResponseWriter, r *http.Request) {
			if r.ProtoMajor != 2 {
				t.Errorf("request came over %s", r.Proto)
			}
			panic(http.ErrAbortHandler)
		}
		s.EnableHTTP2 = true
		s.StartTLS()
		if _, err := send(opCtx(protocol.OpGenerate, ""), s.client(t, 1), s.URL, "{}"); err == nil || s.sent() != 1 {
			t.Errorf("error %v, %d sends; want one failed send", err, s.sent())
		}
	})
}

type brokenReader struct{ err error }

func (r brokenReader) Read([]byte) (int, error) { return 0, r.err }

func TestRequestWhoseOwnBodyFailsIsNotSentAgain(t *testing.T) {
	socket := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	for name, body := range map[string]func() io.Reader{
		"read error":        func() io.Reader { return io.MultiReader(strings.NewReader("half"), brokenReader{errors.New("disk")}) },
		"socket read error": func() io.Reader { return io.MultiReader(strings.NewReader("half"), brokenReader{socket}) },
		"too short":         func() io.Reader { return strings.NewReader("half") },
		"too long":          func() io.Reader { return strings.NewReader("much too long") },
	} {
		for proto, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
			t.Run(proto+" "+name, func(t *testing.T) {
				s := newDroppingServer(t)
				s.drop = func(_ http.ResponseWriter, r *http.Request) {
					if _, err := io.Copy(io.Discard, r.Body); err != nil {
						panic(http.ErrAbortHandler)
					}
					<-r.Context().Done()
				}
				s.EnableHTTP2 = http2
				s.StartTLS()
				req, _ := http.NewRequestWithContext(opCtx(protocol.OpGenerate, ""), http.MethodPost, s.URL, body())
				req.ContentLength = 8
				var again atomic.Int32
				req.GetBody = func() (io.ReadCloser, error) {
					again.Add(1)
					return io.NopCloser(strings.NewReader("complete")), nil
				}
				if _, err := do(s.client(t, 1), req); err == nil || again.Load() != 0 || s.sent() > 1 {
					t.Errorf("error %v, body asked for again %d times, %d sends; want one failed send", err, again.Load(), s.sent())
				}
			})
		}
	}
}

func TestModelRequestOnAConnectionClosedWithoutAReplyIsSentOnceMore(t *testing.T) {
	s := newDroppingServer(t)
	s.drop = func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		c, _, _ := http.NewResponseController(w).Hijack()
		c.Close()
	}
	s.Start()
	if got, err := send(opCtx(protocol.OpGenerate, ""), s.client(t, 1), s.URL, "{}"); err != nil || got != "answered" || s.sent() != 2 {
		t.Errorf("reply %q, error %v, %d sends; want it answered by the second", got, err, s.sent())
	}
}

func h2Frame(kind, flags byte, stream uint32, payload ...byte) []byte {
	f := binary.BigEndian.AppendUint32(nil, uint32(len(payload))<<8|uint32(kind))
	f = append(f, flags)
	return append(binary.BigEndian.AppendUint32(f, stream), payload...)
}

func h2Reply(stream uint32) []byte {
	const headers, endStreamAndHeaders, status200 = 0x1, 0x5, 0x88
	return h2Frame(headers, endStreamAndHeaders, stream, status200)
}

func startH2FrameServer(t *testing.T, second func(stream uint32) []byte) (*http.Client, string, *atomic.Int32) {
	t.Helper()
	certs := httptest.NewUnstartedServer(nil)
	certs.StartTLS()
	t.Cleanup(certs.Close)
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: certs.TLS.Certificates, NextProtos: []string{"h2"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var requests atomic.Int32
	serve := func(c net.Conn) {
		defer c.Close()
		const data, headers, settings, endStream, ack = 0x0, 0x1, 0x4, 0x1, 0x1
		if _, err := io.CopyN(io.Discard, c, int64(len("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"))); err != nil {
			return
		}
		_, _ = c.Write(h2Frame(settings, 0, 0))
		for {
			head := make([]byte, 9)
			if _, err := io.ReadFull(c, head); err != nil {
				return
			}
			size := binary.BigEndian.Uint32(head) >> 8
			kind, flags, stream := head[3], head[4], binary.BigEndian.Uint32(head[5:])
			if _, err := io.CopyN(io.Discard, c, int64(size)); err != nil {
				return
			}
			switch {
			case kind == settings && flags&ack == 0:
				_, _ = c.Write(h2Frame(settings, ack, 0))
			case (kind == data || kind == headers) && flags&endStream != 0:
				if requests.Add(1) == 2 {
					_, _ = c.Write(second(stream))
					return
				}
				_, _ = c.Write(h2Reply(stream))
			}
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	base := certs.Client().Transport.(*http.Transport).Clone()
	base.ForceAttemptHTTP2 = true
	t.Cleanup(base.CloseIdleConnections)
	return &http.Client{Transport: Upstream(base), Timeout: 10 * time.Second}, "https://" + l.Addr().String(), &requests
}

func TestHTTP2ConnectionTheServerEnded(t *testing.T) {
	const goAway, enhanceYourCalm, protocolViolation = 0x7, 0xb, 0x0
	last := func(stream uint32, code byte) []byte {
		return h2Frame(goAway, 0, 0, append(binary.BigEndian.AppendUint32(nil, stream), 0, 0, 0, code)...)
	}
	for _, c := range []struct {
		name   string
		second func(stream uint32) []byte
		want   int32
	}{
		{"GOAWAY that covers the request", func(s uint32) []byte { return last(s, 0) }, 2},
		{"GOAWAY with an error that covers the request", func(s uint32) []byte { return last(s, enhanceYourCalm) }, 2},
		{"GOAWAY from before the request", func(s uint32) []byte { return last(s-2, 0) }, 3},
		{"no GOAWAY", func(uint32) []byte { return nil }, 3},
		{"a frame that breaks the protocol", func(uint32) []byte { return h2Frame(protocolViolation, 0, 0, 1) }, 2},
		{"a frame that is too large", func(uint32) []byte { return []byte{0xff, 0xff, 0xff, 0, 0, 0, 0, 0, 1} }, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			client, url, requests := startH2FrameServer(t, c.second)
			ctx := opCtx(protocol.OpGenerate, "")
			if _, err := send(ctx, client, url, "{}"); err != nil {
				t.Fatal(err)
			}
			letConnectionsGoIdle()
			_, err := send(ctx, client, url, "{}")
			if got := requests.Load(); got != c.want || (err == nil) != (c.want == 3) {
				t.Errorf("%d requests in all, error %v; want %d", got, err, c.want)
			}
		})
	}
}

func TestRequestsWaitingOnABusyConnectionAreNotSentAgain(t *testing.T) {
	const waiting = 30
	for _, c := range []struct {
		name  string
		after time.Duration
		sends int
	}{
		{"reset at once", 0, waiting + 1},
		{"reset while the server works", staleShowsWithin + 500*time.Millisecond, waiting},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newDroppingServer(t)
			arrived := make(chan struct{}, waiting)
			s.drop = func(_ http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				arrived <- struct{}{}
				<-r.Context().Done()
			}
			s.EnableHTTP2 = true
			s.StartTLS()
			base := s.Client().Transport.(*http.Transport).Clone()
			base.ForceAttemptHTTP2 = true
			first := &dyingConn{err: &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}}
			base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err != nil || first.Conn != nil {
					return conn, err
				}
				first.Conn = conn
				return first, nil
			}
			t.Cleanup(base.CloseIdleConnections)
			client := &http.Client{Transport: Upstream(base), Timeout: 10 * time.Second}
			s.warm(t, client, context.Background(), 1)
			errs := make(chan error, waiting)
			for range waiting {
				go func() {
					_, err := send(opCtx(protocol.OpGenerate, ""), client, s.URL, "{}")
					errs <- err
				}()
				<-arrived
			}
			time.Sleep(c.after)
			first.dead.Store(true)
			_ = first.SetReadDeadline(time.Unix(1, 0))
			failed := 0
			for range waiting {
				if <-errs != nil {
					failed++
				}
			}
			if want := 2*waiting - c.sends; failed != want || s.sent() != c.sends {
				t.Errorf("%d requests failed, %d sends; want %d and %d", failed, s.sent(), want, c.sends)
			}
		})
	}
}

func TestLateResetIsNotSentAgain(t *testing.T) {
	s := newDroppingServer(t)
	s.drop = func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
		reset(w, r)
	}
	s.Start()
	if _, err := send(opCtx(protocol.OpGenerate, ""), s.client(t, 1), s.URL, "{}"); err == nil || s.sent() != 1 {
		t.Errorf("error %v, %d sends; want one failed send", err, s.sent())
	}
}

func TestTimeoutOfTheSecondSendIsNotRetryable(t *testing.T) {
	captureTimeoutLogs(t)
	for name, answer := range map[string]func(http.ResponseWriter){
		"no headers": func(http.ResponseWriter) {},
		"no body":    func(w http.ResponseWriter) { w.(http.Flusher).Flush() },
	} {
		for resent, idle := range map[bool]int{true: 1, false: 0} {
			t.Run(fmt.Sprintf("%s, sent again %v", name, resent), func(t *testing.T) {
				s := newDroppingServer(t)
				s.dropNew = true
				s.drop = func(w http.ResponseWriter, r *http.Request) {
					if resent && s.sent() == 1 {
						reset(w, r)
						return
					}
					_, _ = io.Copy(io.Discard, r.Body)
					answer(w)
					<-r.Context().Done()
				}
				s.Start()
				c := s.client(t, idle)
				ctx := context.WithValue(context.Background(), timeoutRecordKey{}, &timeoutRecord{})
				ctx = context.WithValue(ctx, upstreamInfoKey{}, Info{Operation: protocol.OpGenerate, Stream: true,
					Timeouts: &protocol.Timeouts{HeaderMS: msPtr(200), IdleMS: msPtr(200)}})
				_, err := send(ctx, c, s.URL, "{}")
				e := retrySafeTimeout(ctx, &llm.Error{Code: llm.CodeUnavailable, Retryable: Retryable(err)})
				if err == nil || e.Retryable == resent {
					t.Errorf("error %v, retryable %v after %d sends", err, e.Retryable, s.sent())
				}
			})
		}
	}
}

func TestTimeoutWhileTheSecondSendConnectsIsNotRetryable(t *testing.T) {
	captureTimeoutLogs(t)
	s := newDroppingServer(t)
	s.Start()
	var dials atomic.Int32
	base := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if dials.Add(1) == 1 {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	t.Cleanup(base.CloseIdleConnections)
	client := &http.Client{Transport: Upstream(base)}
	s.warm(t, client, context.Background(), 1)
	ctx := context.WithValue(context.Background(), timeoutRecordKey{}, &timeoutRecord{})
	ctx = context.WithValue(ctx, upstreamInfoKey{}, Info{Operation: protocol.OpGenerate, Stream: true,
		Timeouts: &protocol.Timeouts{HeaderMS: msPtr(200)}})
	_, err := send(ctx, client, s.URL, "{}")
	e := retrySafeTimeout(ctx, &llm.Error{Code: llm.CodeUnavailable, Retryable: Retryable(err)})
	if err == nil || e.Retryable || s.sent() != 1 || dials.Load() != 2 {
		t.Errorf("error %v, retryable %v after %d sends and %d dials", err, e.Retryable, s.sent(), dials.Load())
	}
}

func TestLateSilenceIsNotSentAgain(t *testing.T) {
	limit := silenceShowsWithin
	silenceShowsWithin = 100 * time.Millisecond
	t.Cleanup(func() { silenceShowsWithin = limit })
	s := newDroppingServer(t)
	arrived := make(chan struct{})
	s.drop = func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(arrived)
		<-r.Context().Done()
	}
	s.Start()
	base := &http.Transport{}
	first := &dyingConn{err: &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ETIMEDOUT)}}
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil || first.Conn != nil {
			return conn, err
		}
		first.Conn = conn
		return first, nil
	}
	t.Cleanup(base.CloseIdleConnections)
	client := &http.Client{Transport: Upstream(base), Timeout: 10 * time.Second}
	s.warm(t, client, context.Background(), 1)
	go func() {
		<-arrived
		time.Sleep(2 * silenceShowsWithin)
		first.dead.Store(true)
		_ = first.SetReadDeadline(time.Unix(1, 0))
	}()
	if _, err := send(opCtx(protocol.OpGenerate, ""), client, s.URL, "{}"); err == nil || s.sent() != 1 {
		t.Errorf("error %v, %d sends; want one failed send", err, s.sent())
	}
}

func shortResendLimits(t *testing.T, connect, handshake time.Duration) {
	c, h := resendConnectsWithin, resendHandshakesWithin
	resendConnectsWithin, resendHandshakesWithin = connect, handshake
	t.Cleanup(func() { resendConnectsWithin, resendHandshakesWithin = c, h })
}

type slowConn struct {
	net.Conn
	wait time.Duration
}

func (c *slowConn) Read(p []byte) (int, error) {
	time.Sleep(c.wait)
	c.wait = 0
	return c.Conn.Read(p)
}

func TestSecondSendGivesUpWithoutAConnection(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() })
	for _, c := range []struct {
		name   string
		dial   func(ctx context.Context, addr string) (net.Conn, error)
		proxy  bool
		within time.Duration
	}{
		{"address silent", func(ctx context.Context, _ string) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() }, false, time.Second},
		{"proxy silent", func(ctx context.Context, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", silent.Addr().String())
		}, true, time.Second},
		{"handshake silent", func(ctx context.Context, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", silent.Addr().String())
		}, false, 2 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			shortResendLimits(t, 200*time.Millisecond, 600*time.Millisecond)
			s := newDroppingServer(t)
			s.StartTLS()
			base := s.Client().Transport.(*http.Transport).Clone()
			var dials atomic.Int32
			base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if dials.Add(1) == 1 {
					return (&net.Dialer{}).DialContext(ctx, network, addr)
				}
				return c.dial(ctx, addr)
			}
			t.Cleanup(base.CloseIdleConnections)
			info := Info{Operation: protocol.OpGenerate}
			if c.proxy {
				scheme, addr, _ := startHTTPProxy(t, "pw")
				info.ProxyURL = scheme + "://alice:pw@" + addr
			}
			ctx := context.WithValue(context.Background(), upstreamInfoKey{}, info)
			client := &http.Client{Transport: Upstream(base)}
			s.warm(t, client, ctx, 1)
			start := time.Now()
			_, err := send(ctx, client, s.URL, "{}")
			if took := time.Since(start); err == nil || Retryable(err) || errors.Is(err, context.Canceled) || took > c.within || s.sent() != 1 || dials.Load() != 2 {
				t.Errorf("error %v after %v, %d sends, %d dials; want an error that is not retryable within %v", err, took, s.sent(), dials.Load(), c.within)
			}
		})
	}
}

func TestSecondSendWaitsForASlowHandshakeAndReply(t *testing.T) {
	shortResendLimits(t, 200*time.Millisecond, 600*time.Millisecond)
	s := newDroppingServer(t)
	s.StartTLS()
	answer := s.Config.Handler
	s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/warm" && s.sent() == 1 {
			time.Sleep(900 * time.Millisecond)
		}
		answer.ServeHTTP(w, r)
	})
	base := s.Client().Transport.(*http.Transport).Clone()
	var dials atomic.Int32
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil || dials.Add(1) == 1 {
			return c, err
		}
		return &slowConn{c, 400 * time.Millisecond}, nil
	}
	t.Cleanup(base.CloseIdleConnections)
	client := &http.Client{Transport: Upstream(base)}
	s.warm(t, client, context.Background(), 1)
	if got, err := send(opCtx(protocol.OpGenerate, ""), client, s.URL, "{}"); err != nil || got != "answered" {
		t.Errorf("reply %q, error %v; want the second send to be answered", got, err)
	}
}

type dyingConn struct {
	net.Conn
	dead     atomic.Bool
	err      error
	dieAfter time.Duration
}

func (c *dyingConn) Write(p []byte) (int, error) {
	if !c.dead.Load() {
		return c.Conn.Write(p)
	}
	if c.err != nil {
		_ = c.SetReadDeadline(time.Now().Add(c.dieAfter))
	}
	return len(p), nil
}

func (c *dyingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil && c.dead.Load() && c.err != nil {
		err = c.err
	}
	return n, err
}

func TestModelRequestOnADeadConnectionIsSentOnceMore(t *testing.T) {
	timeout := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ETIMEDOUT)}
	for _, c := range []struct {
		name  string
		http2 bool
		err   error
	}{
		{"HTTP/1.1 TCP timeout", false, timeout},
		{"HTTP/2 TCP timeout", true, timeout},
		{"HTTP/2 connection reset", true, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}},
		{"HTTP/2 end of connection", true, io.EOF},
		{"HTTP/1.1 closed under TLS", false, net.ErrClosed},
		{"HTTP/2 closed under TLS", true, net.ErrClosed},
		{"HTTP/2 ping unanswered", true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newDroppingServer(t)
			s.EnableHTTP2 = c.http2
			s.StartTLS()
			base := s.Client().Transport.(*http.Transport).Clone()
			base.ForceAttemptHTTP2 = c.http2
			base.HTTP2 = &http.HTTP2Config{SendPingTimeout: staleShowsWithin, PingTimeout: 200 * time.Millisecond}
			first := &dyingConn{err: c.err}
			var dials atomic.Int32
			base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err != nil || dials.Add(1) != 1 {
					return conn, err
				}
				first.Conn = conn
				return first, nil
			}
			t.Cleanup(base.CloseIdleConnections)
			client := &http.Client{Transport: Upstream(base), Timeout: 10 * time.Second}
			s.warm(t, client, context.Background(), 1)
			first.dead.Store(true)
			got, err := send(opCtx(protocol.OpGenerate, ""), client, s.URL, "the body")
			if err != nil || got != "answered" || dials.Load() != 2 || s.sent() != 1 || s.bodies[0] != "the body" {
				t.Errorf("reply %q, error %v, %d connections, bodies %q; want it answered on a second connection", got, err, dials.Load(), s.bodies)
			}
		})
	}
}

type ackCountingConn struct {
	*dyingConn
	acked ackedBytes
}

func (c ackCountingConn) ackedBytes() ackedBytes { return c.acked }

func TestUnacknowledgedRequestIsSentOnceMoreOnlyWhenNoByteWasAcknowledged(t *testing.T) {
	taken, later, unknown := ackedBytes{count: 7, known: true}, ackedBytes{count: 8, known: true}, ackedBytes{}
	for _, c := range []struct {
		name  string
		http2 bool
		dead  ackedBytes
		sends int
	}{
		{"HTTP/1.1", false, taken, 1},
		{"HTTP/2", true, taken, 1},
		{"HTTP/1.1, received in part before the silence", false, later, 0},
		{"HTTP/2, received before the silence", true, later, 0},
		{"HTTP/1.1, count unknown", false, unknown, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newDroppingServer(t)
			s.EnableHTTP2 = c.http2
			s.StartTLS()
			base := s.Client().Transport.(*http.Transport).Clone()
			base.ForceAttemptHTTP2 = c.http2
			first := &dyingConn{err: &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", unackedSocketError{syscall.ETIMEDOUT, c.dead})}, dieAfter: 100 * time.Millisecond}
			var dials atomic.Int32
			base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err != nil || dials.Add(1) != 1 {
					return conn, err
				}
				first.Conn = conn
				return ackCountingConn{first, taken}, nil
			}
			t.Cleanup(base.CloseIdleConnections)
			client := &http.Client{Transport: Upstream(base), Timeout: 10 * time.Second}
			s.warm(t, client, context.Background(), 1)
			first.dead.Store(true)
			ctx, _ := withUpstreamInfo(context.Background(), protocol.Call{Op: protocol.OpGenerate, Account: &protocol.Account{ID: "a"}})
			got, err := send(ctx, client, s.URL, "the body")
			if answered := err == nil && got == "answered"; answered != (c.sends == 1) || s.sent() != c.sends || err != nil && !Retryable(err) {
				t.Errorf("reply %q, error %v, %d sends reached the server; want %d", got, err, s.sent(), c.sends)
			}
			if c.sends == 1 && timeoutRecordFrom(ctx).wasCut() {
				t.Error("the account is reported as silent although it answered")
			}
		})
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUnacknowledgedHandshakeIsNotSentAgain(t *testing.T) {
	failed := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", unackedSocketError{syscall.ETIMEDOUT, ackedBytes{known: true}})}
	for name, earlier := range map[string]bool{"no connection": false, "after an earlier connection": true} {
		t.Run(name, func(t *testing.T) {
			next := transportFunc(func(req *http.Request) (*http.Response, error) {
				trace := httptrace.ContextClientTrace(req.Context())
				if earlier {
					near, far := net.Pipe()
					defer near.Close()
					defer far.Close()
					trace.GetConn("upstream.test:443")
					trace.GotConn(httptrace.GotConnInfo{Conn: ackCountingConn{&dyingConn{Conn: near}, ackedBytes{known: true}}})
				}
				trace.GetConn("upstream.test:443")
				return nil, failed
			})
			rt := replayTransport{next: next, newConn: func() (http.RoundTripper, error) {
				t.Error("the request was sent again")
				return nil, errors.New("no")
			}}
			req, _ := http.NewRequest(http.MethodPost, "https://upstream.test", strings.NewReader("{}"))
			if _, err := rt.RoundTrip(req); !errors.Is(err, failed) {
				t.Errorf("error %v, want the handshake's own", err)
			}
		})
	}
}

func TestResendAfterMissingAcknowledgementsHasItsOwnHeaderLimit(t *testing.T) {
	logs := captureTimeoutLogs(t)
	const limit = 600 * time.Millisecond
	s := newDroppingServer(t)
	s.Start()
	answer := s.Config.Handler
	s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/warm" {
			time.Sleep(limit * 2 / 3)
		}
		answer.ServeHTTP(w, r)
	})
	acked := ackedBytes{known: true}
	first := &dyingConn{}
	var dials atomic.Int32
	base := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil || dials.Add(1) != 1 {
			return conn, err
		}
		first.Conn = conn
		return ackCountingConn{first, acked}, nil
	}}
	t.Cleanup(base.CloseIdleConnections)
	client := &http.Client{Transport: Upstream(base)}
	s.warm(t, client, context.Background(), 1)
	first.err = &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", unackedSocketError{syscall.ETIMEDOUT, acked})}
	first.dieAfter = limit * 2 / 3
	first.dead.Store(true)
	ctx, _ := withUpstreamInfo(context.Background(), protocol.Call{Op: protocol.OpGenerate, Request: &llm.Request{Stream: true},
		Account: &protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{HeaderMS: msPtr(limit.Milliseconds())}}})
	if got, err := send(ctx, client, s.URL, "{}"); err != nil || got != "answered" {
		t.Errorf("reply %q, error %v, log %s; want the second send answered within a header limit of its own", got, err, logs)
	}
}

type heldLog struct {
	fired, release chan struct{}
	once           sync.Once
}

func (l *heldLog) Write(p []byte) (int, error) {
	l.once.Do(func() { close(l.fired) })
	<-l.release
	return len(p), nil
}

func TestTimeoutThatMeetsTheSecondConnectionIsNotRetryable(t *testing.T) {
	log := &heldLog{fired: make(chan struct{}), release: make(chan struct{})}
	timeoutLogMu.Lock()
	before := timeoutLog
	timeoutLog = log
	timeoutLogMu.Unlock()
	t.Cleanup(func() {
		timeoutLogMu.Lock()
		timeoutLog = before
		timeoutLogMu.Unlock()
	})
	s := newDroppingServer(t)
	s.dropNew = true
	s.drop = func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(log.release)
		<-r.Context().Done()
	}
	s.Start()
	acked := ackedBytes{known: true}
	first := &dyingConn{err: &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", unackedSocketError{syscall.ETIMEDOUT, acked})}}
	base := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if first.Conn != nil {
			<-log.fired
			return (&net.Dialer{}).DialContext(context.WithoutCancel(ctx), network, addr)
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		first.Conn = conn
		return ackCountingConn{first, acked}, err
	}}
	t.Cleanup(base.CloseIdleConnections)
	client := &http.Client{Transport: Upstream(base)}
	s.warm(t, client, context.Background(), 1)
	first.dead.Store(true)
	ctx, _ := withUpstreamInfo(context.Background(), protocol.Call{Op: protocol.OpGenerate, Request: &llm.Request{Stream: true},
		Account: &protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{HeaderMS: msPtr(200)}}})
	_, err := send(ctx, client, s.URL, "{}")
	e := retrySafeTimeout(ctx, &llm.Error{Code: llm.CodeUnavailable, Retryable: Retryable(err)})
	if err == nil || e.Retryable || s.sent() != 1 {
		t.Errorf("error %v, retryable %v after the second send reached the server %d times", err, e.Retryable, s.sent())
	}
}

func TestBothSendsShareOneHeaderLimit(t *testing.T) {
	logs := captureTimeoutLogs(t)
	s := newDroppingServer(t)
	s.dropNew = true
	const limit = 600 * time.Millisecond
	first := true
	s.drop = func(w http.ResponseWriter, r *http.Request) {
		if first {
			first = false
			time.Sleep(limit / 2)
			reset(w, r)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}
	s.Start()
	c := s.client(t, 1)
	ctx := context.WithValue(context.Background(), timeoutRecordKey{}, &timeoutRecord{})
	ctx = context.WithValue(ctx, upstreamInfoKey{}, Info{Operation: protocol.OpGenerate, Stream: true,
		Timeouts: &protocol.Timeouts{HeaderMS: msPtr(limit.Milliseconds())}})
	start := time.Now()
	_, err := send(ctx, c, s.URL, "{}")
	if took := time.Since(start); err == nil || Retryable(err) || s.sent() != 2 || took < limit || took >= limit*3/2 {
		t.Errorf("error %v after %v and %d sends; want both sends cut together after %v", err, took, s.sent(), limit)
	}
	if n := strings.Count(logs.String(), "header limit"); n != 1 {
		t.Errorf("%d timeouts logged, want 1: %s", n, logs)
	}
}

func TestErrorAfterTwoSendsIsNeverRetryable(t *testing.T) {
	timeout := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ETIMEDOUT)}
	s := newDroppingServer(t)
	s.dropNew = true
	s.Start()
	base := &http.Transport{}
	first := &dyingConn{err: timeout}
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil || first.Conn != nil {
			return conn, err
		}
		first.Conn = conn
		return first, nil
	}
	t.Cleanup(base.CloseIdleConnections)
	client := &http.Client{Transport: Upstream(base)}
	s.warm(t, client, context.Background(), 1)
	first.dead.Store(true)
	_, err := send(opCtx(protocol.OpGenerate, ""), client, s.URL, "{}")
	var op *net.OpError
	if err == nil || Retryable(err) || errors.As(err, &op) || !strings.Contains(err.Error(), "; sent again on a new connection: ") {
		t.Errorf("error %v, want both failures named and neither passed on by type", err)
	}
	if s.sent() != 1 {
		t.Errorf("%d sends reached the server after the one that was lost, want 1", s.sent())
	}
}

func TestSecondSendGoesThroughTheProxyWithTheSameHeaders(t *testing.T) {
	scheme, addr, proxyConns := startHTTPProxy(t, "pw")
	s := newDroppingServer(t)
	s.StartTLS()
	c := s.client(t, 0)
	ctx := context.WithValue(context.Background(), upstreamInfoKey{}, Info{Operation: protocol.OpGenerate,
		ProxyURL: scheme + "://alice:pw@" + addr, Headers: map[string]string{"X-Account": "a"}})
	s.warm(t, c, ctx, 1)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, strings.NewReader("{}"))
	req.Header.Set("Idempotency-Key", "own")
	if got, err := do(c, req); err != nil || got != "answered" {
		t.Fatalf("reply %q, error %v", got, err)
	}
	if n := proxyConns(); n != 2 {
		t.Errorf("%d connections through the proxy, want 2", n)
	}
	if h := s.headers[0]; h.Get("X-Account") != "a" || h.Get("Idempotency-Key") != "own" {
		t.Errorf("second send's headers %v", h)
	}
}

func TestCaptureShowsTheSendThatWasAnswered(t *testing.T) {
	s := newDroppingServer(t)
	s.Start()
	log := &captureLog{}
	var frames bytes.Buffer
	out := &Stream{w: &frames}
	out.startAlive()
	sink := &aliveSink{}
	sink.set(out)
	ctx := context.WithValue(context.Background(), upstreamInfoKey{}, Info{Operation: protocol.OpGenerate, capture: log})
	if _, err := send(withAlive(ctx, sink), s.client(t, 1), s.URL, "the body"); err != nil {
		t.Fatal(err)
	}
	d := log.take()
	if len(d.Upstream) != 1 || d.Upstream[0].Error != "" || d.Upstream[0].Request.Body != "the body" ||
		d.Upstream[0].Response == nil || d.Upstream[0].Response.Body != "answered" {
		t.Errorf("captured %+v, want one answered exchange", d.Upstream)
	}
	if n := strings.Count(frames.String(), protocol.TypeAlive); n != 1 {
		t.Errorf("%d alive frames, want 1", n)
	}
}
