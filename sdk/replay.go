package sdk

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"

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

type replayTransport struct {
	next    http.RoundTripper
	newConn func() (http.RoundTripper, error)
}

func (t replayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.GetBody == nil {
		return t.next.RoundTrip(req)
	}
	var reused, wroteHeaders, replied, bodyFailed atomic.Bool
	trace := &httptrace.ClientTrace{
		GetConn:              func(string) { reused.Store(false) },
		GotConn:              func(c httptrace.GotConnInfo) { reused.Store(c.Reused) },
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
	if err == nil || !reused.Load() || replied.Load() || req.Context().Err() != nil {
		return resp, err
	}
	if bodyFailed.Load() || !connectionFailed(err, wroteHeaders.Load()) {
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
	if socketFailed(err) {
		return true
	}
	return wroteHeaders && !onlyStreamFailed(err) && !timedOut(err)
}

type http2StreamError struct {
	StreamID uint32
	Code     uint32
	Cause    error
}

func (e http2StreamError) Error() string {
	return fmt.Sprintf("HTTP/2 stream %d failed with code %d", e.StreamID, e.Code)
}

func onlyStreamFailed(err error) bool {
	var se http2StreamError
	return errors.As(err, &se)
}

func socketFailed(err error) bool {
	var op *net.OpError
	return errors.As(err, &op)
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
