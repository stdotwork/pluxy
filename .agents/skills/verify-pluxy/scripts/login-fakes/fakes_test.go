package loginfakes

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"testing"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/extensions/codex/codextest"
)

type loggingProxy struct {
	mu  sync.Mutex
	out io.Writer
}

func (p *loggingProxy) log(method, target string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintln(p.out, method, target)
}

func (p *loggingProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.log(r.Method, r.Host)
		tunnel(w, r.Host)
		return
	}
	p.log(r.Method, r.URL.Scheme+"://"+r.URL.Host+r.URL.Path)
	r.RequestURI = ""
	r.Header.Del("Proxy-Authorization")
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for name, values := range resp.Header {
		w.Header()[name] = values
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

func tunnel(w http.ResponseWriter, host string) {
	upstream, err := net.Dial("tcp", host)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer upstream.Close()
	client, buffered, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	fmt.Fprint(client, "HTTP/1.1 200 Connection established\r\n\r\n")
	go io.Copy(upstream, buffered)
	io.Copy(client, upstream)
}

func TestServeFakes(t *testing.T) {
	addresses, proxyLog := os.Getenv("PV_LOGIN_LAB"), os.Getenv("PV_LOGIN_PROXY_LOG")
	if addresses == "" || proxyLog == "" {
		t.Skip("scripts/login-lab starts these fakes")
	}
	out, err := os.Create(proxyLog)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	proxy := httptest.NewServer(&loggingProxy{out: out})
	defer proxy.Close()
	claude, codex := claudetest.New(t), codextest.New(t)
	b, err := json.Marshal(map[string]any{
		"claude_settings": claude.Settings(""),
		"codex_url":       codex.URL,
		"proxy":           proxy.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	if err := os.WriteFile(addresses, b, 0o600); err != nil {
		t.Fatal(err)
	}
	<-stop
}
