package sdk

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type timesOutAfter struct {
	net.Conn
	reply io.Reader
}

func (c timesOutAfter) Read(p []byte) (int, error) {
	if n, err := c.reply.Read(p); err == nil {
		return n, nil
	}
	return 0, &net.OpError{Op: "read", Net: "tcp", Err: syscall.ETIMEDOUT}
}

func TestConnectionTimeoutIsRetrySafeOnlyBeforeAReplyByte(t *testing.T) {
	for _, tt := range []struct {
		name, reply string
		tracked     bool
		code        string
		retryable   bool
	}{
		{name: "no reply byte", code: llm.CodeExtensionTimeout, retryable: true},
		{name: "part of the headers", reply: "HTTP/1.1 200 OK\r\n", code: llm.CodeUnavailable},
		{name: "a tracked send", tracked: true, code: llm.CodeUnavailable, retryable: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient(TuneTransport(func(tr *http.Transport) {
				tr.DialContext = func(context.Context, string, string) (net.Conn, error) {
					near, far := net.Pipe()
					sent := make(chan struct{})
					go func() {
						defer close(sent)
						req, err := http.ReadRequest(bufio.NewReader(far))
						if err == nil {
							io.Copy(io.Discard, req.Body)
						}
					}()
					return timesOutAfter{near, afterSend{sent, strings.NewReader(tt.reply)}}, nil
				}
			}))
			ctx, _ := withUpstreamInfo(context.Background(), protocol.Call{Op: protocol.OpGenerate, Account: &protocol.Account{ID: "a"}})
			if tt.tracked {
				ctx, _ = TrackSendContext(ctx)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://upstream.test", strings.NewReader("hello"))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err == nil {
				resp.Body.Close()
				t.Fatal("the request succeeded")
			}
			if !errors.Is(err, syscall.ETIMEDOUT) {
				t.Errorf("error %v, want ETIMEDOUT", err)
			}
			e := retrySafeTimeout(ctx, &llm.Error{Code: llm.CodeUnavailable, Retryable: Retryable(err)})
			if e.Code != tt.code || e.Retryable != tt.retryable {
				t.Errorf("core gets code %s, retryable %v; want %s, %v", e.Code, e.Retryable, tt.code, tt.retryable)
			}
		})
	}
}

type afterSend struct {
	sent  <-chan struct{}
	reply io.Reader
}

func (r afterSend) Read(p []byte) (int, error) {
	<-r.sent
	return r.reply.Read(p)
}
