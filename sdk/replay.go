package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func asksModelOnly(info Info) bool {
	switch info.Operation {
	case protocol.OpGenerate, protocol.OpCountTokens, protocol.TypeSessionTurn:
		return true
	case protocol.OpEndpoint:
		switch info.Format {
		case llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIResponsesInputTokens, llm.FormatOpenAIEmbeddings,
			llm.FormatGeminiEmbedContent, llm.FormatGeminiBatchEmbedContents:
			return true
		}
	}
	return false
}

func (t upstreamTransport) reusing(info Info, to *url.URL) (http.RoundTripper, error) {
	rt, err := t.transport(info.ProxyURL, to)
	if err != nil {
		return nil, err
	}
	if !asksModelOnly(info) {
		return rt, nil
	}
	return replayTransport{next: rt, newConn: func() (http.RoundTripper, error) { return t.oneShot(info.ProxyURL) }}, nil
}

var (
	resendConnectsWithin   = 5 * time.Second
	resendHandshakesWithin = 10 * time.Second
)

var errResendTimedOut = errors.New("timed out")

type takenConn struct {
	net.Conn
	idle  bool
	acked ackedBytes
}

func (c *takenConn) gotNothing() bool { return ackedOn(c.Conn).unchangedSince(c.acked) }

type replayTransport struct {
	next    http.RoundTripper
	newConn func() (http.RoundTripper, error)
}

func (t replayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.GetBody == nil {
		return t.next.RoundTrip(req)
	}
	var wroteHeaders, replied atomic.Bool
	var took atomic.Pointer[takenConn]
	var body bodyReads
	trace := &httptrace.ClientTrace{
		GetConn: func(string) { took.Store(nil) },
		GotConn: func(c httptrace.GotConnInfo) {
			wroteHeaders.Store(false)
			took.Store(&takenConn{Conn: c.Conn, idle: c.Reused && c.WasIdle, acked: ackedOn(c.Conn)})
		},
		WroteHeaders:         func() { wroteHeaders.Store(true) },
		GotFirstResponseByte: func() { replied.Store(true) },
	}
	first := req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	first.Body = body.check(req.Body, req.ContentLength)
	first.GetBody = func() (io.ReadCloser, error) {
		b, err := req.GetBody()
		return body.check(b, req.ContentLength), err
	}
	resp, err := t.next.RoundTrip(first)
	conn := took.Load()
	if err == nil || conn == nil || body.failed.Load() || req.Context().Err() != nil || !connectionFailed(err, wroteHeaders.Load()) {
		return resp, err
	}
	if !replied.Load() && (conn.gotNothing() || conn.idle && body.cutShort(req.ContentLength)) {
		return t.sendAgain(req, err)
	}
	if !connectionTimedOut(err) {
		timeoutRecordFrom(req.Context()).markAnswerLost()
	}
	return nil, err
}

func (t replayTransport) sendAgain(req *http.Request, firstErr error) (*http.Response, error) {
	resp, connected, err := t.sendOnNewConn(req)
	switch {
	case err == nil:
		return resp, nil
	case errors.Is(err, errNotSentAgain):
		return nil, firstErr
	case !connected:
		return nil, neverSentError{fmt.Errorf("%v; no new connection to send the request again: %w; the provider did not run it, so trying again is safe", firstErr, err)}
	}
	timeoutRecordFrom(req.Context()).markAnswerLost()
	return nil, fmt.Errorf("%v; sent again on a new connection: %v", firstErr, err)
}

var errNotSentAgain = errors.New("the request could not be prepared for a second send")

func (t replayTransport) sendOnNewConn(req *http.Request) (resp *http.Response, connected bool, err error) {
	rt, err := t.newConn()
	if err != nil {
		return nil, false, errNotSentAgain
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, false, errNotSentAgain
	}
	ctx, cancel := context.WithCancel(req.Context())
	noConnection := time.AfterFunc(resendConnectsWithin, cancel)
	var got atomic.Bool
	again := req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		TLSHandshakeStart: func() {
			if noConnection.Stop() {
				noConnection.Reset(resendHandshakesWithin)
			}
		},
		GotConn: func(httptrace.GotConnInfo) {
			noConnection.Stop()
			got.Store(true)
			timeoutRecordFrom(ctx).markSentAgain()
		},
	}))
	again.Body = body
	resp, err = rt.RoundTrip(again)
	if err != nil {
		noConnection.Stop()
		cancel()
		if !got.Load() && errors.Is(err, context.Canceled) && req.Context().Err() == nil {
			err = errResendTimedOut
		}
		return nil, got.Load(), err
	}
	resp.Body = &closingBody{ReadCloser: resp.Body, done: cancel}
	return resp, true, nil
}

type bodyReads struct {
	failed, whole atomic.Bool
}

func (r *bodyReads) check(body io.ReadCloser, size int64) io.ReadCloser {
	if body == nil || body == http.NoBody {
		return body
	}
	return &checkedBody{ReadCloser: body, left: size, sized: size > 0, reads: r}
}

func (r *bodyReads) cutShort(size int64) bool { return size > 0 && !r.whole.Load() }

type checkedBody struct {
	io.ReadCloser
	left  int64
	sized bool
	reads *bodyReads
}

func (b *checkedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	if b.left <= 0 || err == io.EOF {
		b.reads.whole.Store(true)
	}
	wrongSize := b.sized && (b.left < 0 || err == io.EOF && b.left > 0)
	if wrongSize || err != nil && err != io.EOF {
		b.reads.failed.Store(true)
	}
	return n, err
}

func connectionFailed(err error, wroteHeaders bool) bool {
	var op *net.OpError
	if errors.As(err, &op) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	return wroteHeaders && untyped(err)
}

var untypedError = reflect.TypeOf(errors.New(""))

func untyped(err error) bool {
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(next) {
		err = next
	}
	return reflect.TypeOf(err) == untypedError
}
