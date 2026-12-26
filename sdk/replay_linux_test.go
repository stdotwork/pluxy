//go:build !386 && !s390x

package sdk

import (
	"context"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

type lateNewsConn struct {
	net.Conn
	wrote chan struct{}
	once  *sync.Once
	ended *chan struct{}
}

func newLateNewsConn(c net.Conn) lateNewsConn {
	ended := make(chan struct{})
	return lateNewsConn{c, make(chan struct{}), &sync.Once{}, &ended}
}

func (c lateNewsConn) NetConn() net.Conn { return c.Conn }

func (c lateNewsConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		close(*c.ended)
		<-c.wrote
	}
	return n, err
}

func (c lateNewsConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	select {
	case <-*c.ended:
		c.once.Do(func() { close(c.wrote) })
	default:
	}
	return n, err
}

func TestRequestThatMeetsAConnectionTheServerJustClosedIsSentOnceMore(t *testing.T) {
	for _, tls := range []bool{false, true} {
		t.Run(map[bool]string{false: "HTTP", true: "HTTPS"}[tls], func(t *testing.T) {
			s := newDroppingServer(t)
			var mu sync.Mutex
			var open []net.Conn
			s.Config.ConnState = func(c net.Conn, state http.ConnState) {
				if state == http.StateNew {
					mu.Lock()
					open = append(open, c)
					mu.Unlock()
				}
			}
			if tls {
				s.StartTLS()
			} else {
				s.Start()
			}
			base := s.transport(t)
			dialed := make(chan lateNewsConn, 2)
			base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				c, err := dialUpstream(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				late := newLateNewsConn(c)
				dialed <- late
				return late, nil
			}
			client := &http.Client{Transport: Upstream(base), Timeout: 10 * time.Second}
			s.warm(t, client, context.Background(), 1)
			first := <-dialed
			mu.Lock()
			if c, ok := open[0].(interface{ NetConn() net.Conn }); ok {
				open[0] = c.NetConn()
			}
			open[0].Close()
			mu.Unlock()
			<-*first.ended
			got, err := send(opCtx(protocol.OpGenerate, ""), client, s.URL, "{}")
			if err != nil || got != "answered" || s.sent() != 1 {
				t.Errorf("reply %q, error %v, %d sends reached the server; want it answered on a new connection", got, err, s.sent())
			}
		})
	}
}
