package sdk

import (
	"errors"
	"fmt"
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

type replayTransport struct {
	next    http.RoundTripper
	newConn func() (http.RoundTripper, error)
}

func (t replayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.GetBody == nil {
		return t.next.RoundTrip(req)
	}
	var reused, replied atomic.Bool
	trace := &httptrace.ClientTrace{
		GetConn:              func(string) { reused.Store(false) },
		GotConn:              func(c httptrace.GotConnInfo) { reused.Store(c.Reused) },
		GotFirstResponseByte: func() { replied.Store(true) },
	}
	resp, err := t.next.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err == nil || !reused.Load() || replied.Load() || req.Context().Err() != nil {
		return resp, err
	}
	if onlyStreamFailed(err) || timedOut(err) && !socketFailed(err) {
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
