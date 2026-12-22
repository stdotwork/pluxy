package sdk

import (
	"crypto/tls"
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
	var reusedHTTP1, replied atomic.Bool
	trace := &httptrace.ClientTrace{
		GetConn:              func(string) { reusedHTTP1.Store(false) },
		GotConn:              func(c httptrace.GotConnInfo) { reusedHTTP1.Store(c.Reused && !speaksHTTP2(c.Conn)) },
		GotFirstResponseByte: func() { replied.Store(true) },
	}
	resp, err := t.next.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err == nil || !reusedHTTP1.Load() || replied.Load() || req.Context().Err() != nil || timedOut(err) {
		return resp, err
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

func speaksHTTP2(c net.Conn) bool {
	t, ok := c.(*tls.Conn)
	return ok && t.ConnectionState().NegotiatedProtocol == "h2"
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
