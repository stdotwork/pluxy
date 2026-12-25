package sdk

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func insecureTLS() *tls.Config { return &tls.Config{InsecureSkipVerify: true} }

func TestNoConnectionFromBeforeSleepIsUsed(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.RemoteAddr)
		if r.URL.Path == "/hold" {
			w.(http.Flusher).Flush()
			<-stop
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	defer close(stop)
	client := NewClient(TuneTransport(func(t *http.Transport) { t.TLSClientConfig = insecureTLS() }))
	defer client.CloseIdleConnections()
	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.ProtoMajor != 2 {
			t.Fatalf("answered over %s, want HTTP/2", resp.Proto)
		}
		addr := make([]byte, 64)
		n, err := resp.Body.Read(addr)
		if n == 0 {
			t.Fatal(err)
		}
		return resp, string(addr[:n])
	}
	_, held := get("/hold")
	if _, addr := get("/"); addr != held {
		t.Fatalf("awake: a request used connection %s, want the open one %s", addr, held)
	}
	pool := client.Transport.(upstreamTransport).proxies
	pool.sleep.lead -= time.Minute
	_, fresh := get("/")
	if fresh == held {
		t.Error("after a sleep a request used the connection from before it")
	}
	if _, addr := get("/"); addr != fresh {
		t.Errorf("the second request after a sleep used %s, want the new connection %s", addr, fresh)
	}
}

func TestSleepDropsProxyTransports(t *testing.T) {
	base := &http.Transport{}
	pool := &proxyPool{direct: &spreadTransport{base: base}}
	get := func(proxy string) *http.Transport {
		t.Helper()
		tr, err := pool.get(base, proxy)
		if err != nil {
			t.Fatal(err)
		}
		if direct, ok := tr.(*spreadTransport); ok {
			return direct.base
		}
		return tr.(*http.Transport)
	}
	const proxy = "http://127.0.0.1:1"
	before := get(proxy)
	if get(proxy) != before || get("") != base {
		t.Fatal("awake: the pool replaced a transport")
	}
	pool.sleep.lead += time.Minute
	if get(proxy) != before || get("") != base {
		t.Fatal("a wall clock set back replaced a transport")
	}
	pool.sleep.lead -= time.Minute
	if after := get(proxy); after == before || after.Proxy == nil {
		t.Error("after a sleep the proxy's transport was kept or lost its proxy")
	}
	if get("") == base {
		t.Error("after a sleep the direct transport was kept")
	}
}

func TestSleepKeepsRegisteredProtocols(t *testing.T) {
	base := &http.Transport{}
	base.RegisterProtocol("record", stubTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	}))
	rt := Upstream(base).(upstreamTransport)
	rt.proxies.sleep.lead -= time.Minute
	for range 2 {
		resp, err := (&http.Client{Transport: rt}).Get("record://host/")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		rt.proxies.sleep.lead -= time.Minute
	}
}
