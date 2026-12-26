package sdk

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func listenRaw(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return l.Addr().String()
}

func cutHandshake(c net.Conn) {
	_, _ = c.Read(make([]byte, 16<<10))
	c.Close()
}

func holdHandshake(t *testing.T) func(net.Conn) {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	return func(c net.Conn) {
		defer c.Close()
		<-done
	}
}

func doFails(t *testing.T, client *http.Client, req *http.Request) error {
	t.Helper()
	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("status %d, want the request to fail", resp.StatusCode)
	}
	return err
}

func proxiedCtx(proxy string) context.Context {
	ctx, _ := withUpstreamInfo(context.Background(), protocol.Call{
		Op:      protocol.OpGenerate,
		Account: &protocol.Account{ID: "a", ProxyURL: proxy},
		Request: &llm.Request{Model: "m"},
	})
	return ctx
}

func callPost(t *testing.T, url string) *http.Request {
	t.Helper()
	return post(t, url).WithContext(proxiedCtx(""))
}

func TestRetryableWhenNoConnectionWasMade(t *testing.T) {
	cut := listenRaw(t, cutHandshake)
	held := listenRaw(t, holdHandshake(t))
	plain := listenRaw(t, func(c net.Conn) {
		defer c.Close()
		_, _ = c.Read(make([]byte, 16<<10))
		_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
	})
	reached := func(http.ResponseWriter, *http.Request) { t.Error("the request reached the server") }
	untrusted := httptest.NewTLSServer(http.HandlerFunc(reached))
	defer untrusted.Close()
	_, httpProxy, _ := startHTTPProxy(t, "right")
	_, socksProxy, _ := startSOCKS5Proxy(t, "right")

	for _, c := range []struct {
		name  string
		base  *http.Transport
		url   string
		proxy string
		check func(error) bool
	}{
		{name: "handshake cut", url: "https://" + cut, check: func(err error) bool { return errors.Is(err, io.EOF) }},
		{name: "handshake cut, http/2 offered", base: &http.Transport{ForceAttemptHTTP2: true}, url: "https://" + cut},
		{name: "handshake timeout", base: &http.Transport{TLSHandshakeTimeout: 50 * time.Millisecond}, url: "https://" + held,
			check: func(err error) bool {
				var u *url.Error
				return errors.As(err, &u) && u.Timeout() && u.Temporary()
			}},
		{name: "certificate not trusted", url: untrusted.URL, check: func(err error) bool {
			var cert *tls.CertificateVerificationError
			return errors.As(err, &cert)
		}},
		{name: "plain http server", url: "https://" + plain, check: func(err error) bool {
			return errors.Is(err, http.ErrSchemeMismatch) && strings.Contains(err.Error(), http.ErrSchemeMismatch.Error())
		}},
		{name: "http proxy refuses CONNECT", url: untrusted.URL, proxy: "http://alice:wrong@" + httpProxy},
		{name: "socks5 proxy refuses", url: untrusted.URL, proxy: "socks5://alice:wrong@" + socksProxy},
		{name: "handshake cut behind a proxy", url: "https://" + cut, proxy: "http://alice:right@" + httpProxy},
	} {
		for _, tracked := range []bool{false, true} {
			name := c.name
			if tracked {
				name += ", tracked"
			}
			t.Run(name, func(t *testing.T) {
				base := c.base
				if base == nil {
					base = &http.Transport{}
				}
				defer base.CloseIdleConnections()
				req := post(t, c.url).WithContext(proxiedCtx(c.proxy))
				sent := func() bool { return false }
				if tracked {
					req, sent = TrackSend(req)
				}
				err := doFails(t, &http.Client{Transport: Upstream(base), Timeout: 10 * time.Second}, req)
				if !Retryable(err) {
					t.Errorf("Retryable(%v) = false, want true", err)
				}
				if sent() {
					t.Errorf("counted as sent: %v", err)
				}
				if c.check != nil && !c.check(err) {
					t.Errorf("the original error is hidden: %#v", err)
				}
			})
		}
	}
}

func TestNotRetryableOnceAConnectionWasMade(t *testing.T) {
	t.Run("connection cut after the request", func(t *testing.T) {
		for _, h2 := range []bool{false, true} {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				panic(http.ErrAbortHandler)
			}))
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			defer srv.Close()
			client := &http.Client{Transport: Upstream(srv.Client().Transport.(*http.Transport)), Timeout: 10 * time.Second}
			if err := doFails(t, client, callPost(t, srv.URL)); Retryable(err) {
				t.Errorf("http/2 %v: Retryable(%v) = true", h2, err)
			}
		}
	})
	t.Run("sent on a first connection, no second one", func(t *testing.T) {
		var hits, conns atomic.Int64
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			if hits.Add(1) == 2 {
				panic(http.ErrAbortHandler)
			}
		}))
		srv.StartTLS()
		defer srv.Close()
		addr := listenRaw(t, func(c net.Conn) {
			if conns.Add(1) > 1 {
				cutHandshake(c)
				return
			}
			up, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				c.Close()
				return
			}
			pipe(c, up)
		})
		client := &http.Client{Transport: Upstream(srv.Client().Transport.(*http.Transport)), Timeout: 10 * time.Second}
		resp, err := client.Get("https://" + addr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		req, _ := http.NewRequestWithContext(proxiedCtx(""), http.MethodGet, "https://"+addr, nil)
		err = doFails(t, client, req)
		if hits.Load() != 2 || conns.Load() != 2 {
			t.Fatalf("%d requests on %d connections, want net/http to retry the second request on a second connection", hits.Load(), conns.Load())
		}
		if Retryable(err) {
			t.Errorf("Retryable(%v) = true for a request the server got on its first connection", err)
		}
	})
	t.Run("redirected", func(t *testing.T) {
		cut := listenRaw(t, cutHandshake)
		srv := httptest.NewServer(http.RedirectHandler("https://"+cut, http.StatusSeeOther))
		defer srv.Close()
		client := &http.Client{Transport: Upstream(&http.Transport{}), Timeout: 10 * time.Second}
		if err := doFails(t, client, callPost(t, srv.URL)); Retryable(err) {
			t.Errorf("Retryable(%v) = true after a server answered with a redirect", err)
		}
	})
	t.Run("an earlier tracked request was sent", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		defer srv.Close()
		client := &http.Client{Transport: Upstream(&http.Transport{}), Timeout: 10 * time.Second}
		ctx, _ := TrackSendContext(proxiedCtx(""))
		resp, err := client.Do(post(t, srv.URL).WithContext(ctx))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		cut := listenRaw(t, cutHandshake)
		if err := doFails(t, client, post(t, "https://"+cut).WithContext(ctx)); Retryable(err) {
			t.Errorf("Retryable(%v) = true after another request of the same tracked context was sent", err)
		}
	})
}

func TestNotRetryableWhenNoConnectionWasSought(t *testing.T) {
	client := &http.Client{Transport: Upstream(&http.Transport{}), Timeout: 10 * time.Second}
	req := callPost(t, "https://127.0.0.1:1")
	req.Header.Set("X-Bad", "a\nb")
	if err := doFails(t, client, req); Retryable(err) {
		t.Errorf("Retryable(%v) = true for a request net/http refused to send anywhere", err)
	}

	base := &http.Transport{}
	base.RegisterProtocol("other", roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("broken after it was sent")
	}))
	client = &http.Client{Transport: Upstream(base)}
	if err := doFails(t, client, callPost(t, "other://host/")); Retryable(err) {
		t.Errorf("Retryable(%v) = true for a protocol that reports no connections", err)
	}
}

func TestEndedContextDuringHandshake(t *testing.T) {
	logs := captureTimeoutLogs(t)
	held := "https://" + listenRaw(t, holdHandshake(t))
	client := &http.Client{Transport: Upstream(&http.Transport{})}

	ctx, cancel := context.WithCancel(proxiedCtx(""))
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{TLSHandshakeStart: cancel})
	if err := doFails(t, client, post(t, held).WithContext(ctx)); Retryable(err) || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: Retryable(%v) = %v", err, Retryable(err))
	}

	ctx, cancel = context.WithTimeout(proxiedCtx(""), 50*time.Millisecond)
	defer cancel()
	if err := doFails(t, client, post(t, held).WithContext(ctx)); Retryable(err) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline: Retryable(%v) = %v", err, Retryable(err))
	}

	err := doFails(t, client, post(t, held).WithContext(callCtx("a", true, &protocol.Timeouts{HeaderMS: msPtr(50)})))
	var te *timeoutError
	if !errors.As(err, &te) || te.kind != timeoutHeader || !Retryable(err) {
		t.Errorf("header limit: %#v, want the retryable header timeout", err)
	}
	if !strings.Contains(logs.String(), "header limit") {
		t.Errorf("the header timeout was not logged: %q", logs.String())
	}
}

func TestNeverSentKeepsTracesAndCapture(t *testing.T) {
	cut := "https://" + listenRaw(t, cutHandshake)
	var sought, handshakes atomic.Int64
	c := &captureLog{}
	ctx := context.WithValue(context.Background(), upstreamInfoKey{}, Info{capture: c})
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn:          func(string) { sought.Add(1) },
		TLSHandshakeDone: func(tls.ConnectionState, error) { handshakes.Add(1) },
	})
	client := &http.Client{Transport: Upstream(&http.Transport{}), Timeout: 10 * time.Second}
	err := doFails(t, client, post(t, cut).WithContext(ctx))
	if !Retryable(err) {
		t.Errorf("Retryable(%v) = false for a captured request", err)
	}
	if sought.Load() != 1 || handshakes.Load() != 1 {
		t.Errorf("the caller's trace saw %d connections sought and %d handshakes, want 1 and 1", sought.Load(), handshakes.Load())
	}
	d := c.take()
	if d == nil || len(d.Upstream) != 1 || d.Upstream[0].Error != "EOF" {
		t.Errorf("captured %+v, want one exchange that ended with EOF", d)
	}
}
