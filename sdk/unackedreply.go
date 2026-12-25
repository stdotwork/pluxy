package sdk

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"syscall"
	"time"
)

const timeoutAcknowledgement = "acknowledgement"

type unackedSocketError struct {
	syscall.Errno
	acked ackedBytes
}

type ackedBytes struct {
	count uint64
	known bool
}

func (a ackedBytes) unchangedSince(before ackedBytes) bool {
	return a.known && before.known && a.count == before.count
}

func ackedOn(c net.Conn) ackedBytes {
	for c != nil {
		if a, ok := c.(interface{ ackedBytes() ackedBytes }); ok {
			return a.ackedBytes()
		}
		wrapped, ok := c.(interface{ NetConn() net.Conn })
		if !ok {
			break
		}
		c = wrapped.NetConn()
	}
	return ackedBytes{}
}

func (e unackedSocketError) Unwrap() error { return e.Errno }

type unackedError struct{ cause error }

func (e *unackedError) Error() string {
	return fmt.Sprintf("upstream did not acknowledge the request: %v", e.cause)
}

func (e *unackedError) Unwrap() error { return e.cause }

type unackedTransport struct {
	next    http.RoundTripper
	account string
}

func (t unackedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	var replied atomic.Bool
	trace := &httptrace.ClientTrace{GotFirstResponseByte: func() { replied.Store(true) }}
	start := time.Now()
	resp, err := t.next.RoundTrip(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	if err == nil || replied.Load() || ctx.Err() != nil || !connectionTimedOut(err) {
		return resp, err
	}
	timeoutRecordFrom(ctx).note(ctx, &timeoutError{kind: timeoutAcknowledgement, retryable: true})
	LogTimeout(timeoutAcknowledgement, t.account, time.Since(start).Round(time.Millisecond))
	return nil, &unackedError{err}
}

func connectionTimedOut(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op != "dial" && errors.Is(op, syscall.ETIMEDOUT)
}
