package sdk

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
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

func (t upstreamTransport) reusing(info Info) (http.RoundTripper, error) {
	rt, err := t.transport(info.ProxyURL)
	if err != nil {
		return nil, err
	}
	if !asksModelOnly(info) {
		return rt, nil
	}
	return replayTransport{next: rt, newConn: func() (http.RoundTripper, error) { return t.oneShot(info.ProxyURL) }}, nil
}

var idleDropShowsWithin = 45 * time.Second

type replayTransport struct {
	next    http.RoundTripper
	newConn func() (http.RoundTripper, error)
}

func (t replayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.GetBody == nil {
		return t.next.RoundTrip(req)
	}
	var tookIdle, wroteHeaders, replied, bodyFailed atomic.Bool
	var took atomic.Int64
	trace := &httptrace.ClientTrace{
		GetConn: func(string) { tookIdle.Store(false) },
		GotConn: func(c httptrace.GotConnInfo) {
			took.Store(time.Now().UnixNano())
			tookIdle.Store(c.WasIdle)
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
	if err == nil || !tookIdle.Load() || replied.Load() || req.Context().Err() != nil {
		return resp, err
	}
	if time.Since(time.Unix(0, took.Load())) > idleDropShowsWithin || bodyFailed.Load() || !connectionFailed(err, wroteHeaders.Load()) {
		return nil, err
	}
	rt, connErr := t.newConn()
	if connErr != nil {
		return nil, err
	}
	body, bodyErr := req.GetBody()
	if bodyErr != nil {
		return nil, err
	}
	again := *req
	again.Body = body
	resp, againErr := rt.RoundTrip(&again)
	if againErr != nil {
		return nil, fmt.Errorf("%w; sent again on a new connection: %v", err, againErr)
	}
	return resp, nil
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
