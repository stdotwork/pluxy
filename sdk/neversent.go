package sdk

import (
	"crypto/tls"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
)

type neverSentError struct{ error }

func (e neverSentError) Unwrap() error { return e.error }

func (e neverSentError) Timeout() bool {
	t, ok := e.error.(interface{ Timeout() bool })
	return ok && t.Timeout()
}

func (e neverSentError) Temporary() bool {
	t, ok := e.error.(interface{ Temporary() bool })
	return ok && t.Temporary()
}

type neverSentTransport struct{ next http.RoundTripper }

func (t neverSentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	followsRedirect := req.Response != nil
	if followsRedirect {
		return t.next.RoundTrip(req)
	}
	ctx := req.Context()
	var sought, got atomic.Bool
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) { sought.Store(true) },
		GotConn: func(httptrace.GotConnInfo) { got.Store(true) },
	})
	resp, err := t.next.RoundTrip(req.WithContext(traced))
	if err == nil || !sought.Load() || got.Load() || ctx.Err() != nil || mayHaveSent(ctx) {
		return resp, err
	}
	return resp, neverSentError{namePlainHTTP(err)}
}

// http.Client looks for a bare tls.RecordHeaderError to name this mistake, and does not unwrap:
// https://github.com/golang/go/blob/go1.26.12/src/net/http/client.go#L270
func namePlainHTTP(err error) error {
	if record, ok := err.(tls.RecordHeaderError); ok && string(record.RecordHeader[:]) == "HTTP/" {
		return http.ErrSchemeMismatch
	}
	return err
}
