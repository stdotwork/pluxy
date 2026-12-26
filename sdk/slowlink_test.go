package sdk

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

const catchUp = 100 * time.Millisecond

type slowLink struct {
	mu    sync.Mutex
	free  time.Time
	speed int
}

func (l *slowLink) carry(n int) {
	l.mu.Lock()
	now := time.Now()
	if now.Sub(l.free) > catchUp {
		l.free = now
	}
	l.free = l.free.Add(time.Duration(n) * time.Second / time.Duration(l.speed))
	wait := l.free.Sub(now)
	l.mu.Unlock()
	time.Sleep(wait)
}

type linkedConn struct {
	net.Conn
	link *slowLink
}

func (c linkedConn) Write(p []byte) (int, error) {
	sent := 0
	for len(p) > 0 {
		n := min(len(p), 4<<10)
		c.link.carry(n)
		m, err := c.Conn.Write(p[:n])
		sent += m
		if err != nil {
			return sent, err
		}
		p = p[n:]
	}
	return sent, nil
}

func TestRequestsShareASlowLink(t *testing.T) {
	const (
		agents      = 6
		size        = 1 << 20
		speed       = 3 << 20
		headerLimit = 600 * time.Millisecond
	)
	var requests atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if _, err := io.Copy(io.Discard, r.Body); err == nil {
			io.WriteString(w, "ok")
		}
	}))
	srv.EnableHTTP2 = true
	srv.Config.HTTP2 = &http.HTTP2Config{MaxReadFrameSize: 1 << 20, MaxReceiveBufferPerConnection: 64 << 20, MaxReceiveBufferPerStream: 8 << 20}
	srv.StartTLS()
	defer srv.Close()
	base := srv.Client().Transport.(*http.Transport).Clone()
	base.ForceAttemptHTTP2 = true
	link := &slowLink{speed: speed}
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return linkedConn{c, link}, nil
	}
	c := &http.Client{Transport: Upstream(base)}
	defer c.CloseIdleConnections()

	for _, mode := range []struct {
		name     string
		stream   bool
		timeouts *protocol.Timeouts
	}{
		{"streamed", true, &protocol.Timeouts{HeaderMS: msPtr(headerLimit.Milliseconds())}},
		{"not streamed", false, &protocol.Timeouts{TotalMS: msPtr(headerLimit.Milliseconds())}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			requests.Store(0)
			post := func(size int) (time.Duration, error) {
				start := time.Now()
				req, err := http.NewRequestWithContext(callCtx("acct-slow-link", mode.stream, mode.timeouts), http.MethodPost, srv.URL, bytes.NewReader(make([]byte, size)))
				if err != nil {
					return 0, err
				}
				resp, err := c.Do(req)
				if err != nil {
					return time.Since(start), err
				}
				defer resp.Body.Close()
				_, err = io.Copy(io.Discard, resp.Body)
				return time.Since(start), err
			}
			if _, err := post(1); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			var slowest atomic.Int64
			for range agents {
				wg.Go(func() {
					took, err := post(size)
					if err != nil {
						t.Errorf("a request failed after %s while the link still carried it: %v", took, err)
					}
					for old := slowest.Load(); int64(took) > old && !slowest.CompareAndSwap(old, int64(took)); old = slowest.Load() {
					}
				})
			}
			time.Sleep(200 * time.Millisecond)
			small, err := post(1 << 10)
			if err != nil {
				t.Errorf("the small request failed: %v", err)
			}
			wg.Wait()
			all := time.Duration(slowest.Load())
			if all < 2*headerLimit {
				t.Fatalf("the uploads took %s, under twice the %s limit: the link was not slow", all, headerLimit)
			}
			if small > all/3 {
				t.Errorf("a small request took %s among uploads that took %s: it waited behind them", small, all)
			}
			if n := requests.Load(); n != agents+2 {
				t.Errorf("the upstream got %d requests, want %d: one was sent twice", n, agents+2)
			}
		})
	}
}
