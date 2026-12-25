package sdktest

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/internal/zstd"
)

// HostRequest is one request an AnyHostServer answered: its Content-Encoding and its body, decoded
// when the encoding is gzip or zstd.
type HostRequest struct {
	Host     string
	Encoding string
	Body     []byte
}

// AnyHostServer is a TLS server that stands in for every host a client tuned with Tune dials. It
// answers each request 200 with an empty JSON object.
type AnyHostServer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	last HostRequest
}

// AnyHost starts an AnyHostServer that is closed when the test ends.
func AnyHost(t testing.TB) *AnyHostServer {
	t.Helper()
	s := &AnyHostServer{}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := HostRequest{Host: r.Host, Encoding: r.Header.Get("Content-Encoding")}
		body, err := io.ReadAll(r.Body)
		switch {
		case err != nil:
		case got.Encoding == "gzip":
			var zr *gzip.Reader
			if zr, err = gzip.NewReader(bytes.NewReader(body)); err == nil {
				body, err = io.ReadAll(zr)
			}
		case got.Encoding == "zstd":
			var zr io.Reader
			if zr, err = zstd.NewReader(body); err == nil {
				body, err = io.ReadAll(zr)
			}
		}
		if err != nil {
			t.Errorf("reading the request body: %v", err)
		}
		got.Body = body
		s.mu.Lock()
		s.last = got
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// Tune points a transport at the server whatever host a request names; pass it to
// sdk.TuneTransport.
func (s *AnyHostServer) Tune(t *http.Transport) {
	t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	t.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, s.srv.Listener.Addr().String())
	}
}

// Last returns the last request the server answered.
func (s *AnyHostServer) Last() HostRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}
