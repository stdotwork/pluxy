package sdk

import (
	"context"
	"crypto/tls"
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

const staleShowsWithin = 2 * time.Second

var (
	silenceShowsWithin     = 45 * time.Second
	resendConnectsWithin   = 5 * time.Second
	resendHandshakesWithin = 10 * time.Second
)

var errResendTimedOut = errors.New("timed out")

type replayTransport struct {
	next    http.RoundTripper
	newConn func() (http.RoundTripper, error)
}

func (t replayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.GetBody == nil {
		return t.next.RoundTrip(req)
	}
	var tookIdle, http2, replied, bodyFailed atomic.Bool
	var wroteHeaders atomic.Bool
	var took atomic.Pointer[time.Time]
	var ackedBefore atomic.Pointer[ackedBytes]
	trace := &httptrace.ClientTrace{
		GetConn: func(string) {
			tookIdle.Store(false)
			ackedBefore.Store(nil)
		},
		GotConn: func(c httptrace.GotConnInfo) {
			now := time.Now()
			took.Store(&now)
			wroteHeaders.Store(false)
			acked := ackedOn(c.Conn)
			ackedBefore.Store(&acked)
			http2.Store(speaksHTTP2(c.Conn))
			tookIdle.Store(c.Reused && c.WasIdle)
		},
		WroteHeaders:         func() { wroteHeaders.Store(true) },
		GotFirstResponseByte: func() { replied.Store(true) },
	}
	first := req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	first.Body = checkBody(req.Body, req.ContentLength, &bodyFailed)
	first.GetBody = func() (io.ReadCloser, error) {
		body, err := req.GetBody()
		return checkBody(body, req.ContentLength, &bodyFailed), err
	}
	resp, err := t.next.RoundTrip(first)
	if err == nil || replied.Load() || bodyFailed.Load() || req.Context().Err() != nil {
		return resp, err
	}
	var unacked unackedSocketError
	if errors.As(err, &unacked) {
		if before := ackedBefore.Load(); before == nil || !unacked.acked.unchangedSince(*before) {
			return nil, err
		}
		return t.sendUnacknowledged(req, err)
	}
	if !tookIdle.Load() || !connectionFailed(err, wroteHeaders.Load()) {
		return nil, err
	}
	showsWithin := staleShowsWithin
	if wentSilent(err, http2.Load()) {
		showsWithin = silenceShowsWithin
	}
	if time.Since(*took.Load()) > showsWithin {
		return nil, err
	}
	return t.sendAgain(req, err)
}

func (t replayTransport) sendAgain(req *http.Request, firstErr error) (*http.Response, error) {
	resp, connected, err := t.sendOnNewConn(req, timeoutRecordFrom(req.Context()).markSendFailed)
	switch {
	case err == nil:
		return resp, nil
	case errors.Is(err, errNotSentAgain):
		return nil, firstErr
	case !connected:
		return nil, fmt.Errorf("%v; no new connection to send the request again: %v", firstErr, err)
	}
	return nil, fmt.Errorf("%v; sent again on a new connection: %v", firstErr, err)
}

func (t replayTransport) sendUnacknowledged(req *http.Request, firstErr error) (*http.Response, error) {
	resp, connected, err := t.sendOnNewConn(req, func() {})
	switch {
	case err == nil:
		return resp, nil
	case errors.Is(err, errNotSentAgain):
		return nil, firstErr
	case !connected:
		return nil, neverSentError{fmt.Errorf("%v; no new connection to send the request again: %w", firstErr, err)}
	}
	return nil, fmt.Errorf("%v; sent again on a new connection: %v", firstErr, err)
}

var errNotSentAgain = errors.New("the request could not be prepared for a second send")

func (t replayTransport) sendOnNewConn(req *http.Request, sending func()) (resp *http.Response, connected bool, err error) {
	rt, err := t.newConn()
	if err != nil {
		return nil, false, errNotSentAgain
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, false, errNotSentAgain
	}
	sending()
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

func speaksHTTP2(c net.Conn) bool {
	t, ok := c.(*tls.Conn)
	return ok && t.ConnectionState().NegotiatedProtocol == "h2"
}

func wentSilent(err error, http2 bool) bool {
	var op *net.OpError
	if errors.As(err, &op) {
		return op.Timeout()
	}
	return http2 && untyped(err)
}

type checkedBody struct {
	io.ReadCloser
	left   int64
	sized  bool
	failed *atomic.Bool
}

func checkBody(body io.ReadCloser, size int64, failed *atomic.Bool) io.ReadCloser {
	if body == nil || body == http.NoBody {
		return body
	}
	return &checkedBody{ReadCloser: body, left: size, sized: size > 0, failed: failed}
}

func (b *checkedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	wrongSize := b.sized && (b.left < 0 || err == io.EOF && b.left > 0)
	if wrongSize || err != nil && err != io.EOF {
		b.failed.Store(true)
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
