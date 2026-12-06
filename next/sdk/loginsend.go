package sdk

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
)

// TrackSend lets an extension tell, after an HTTP request failed, whether the request may have
// reached the server. It returns a copy of req and a function. Send the copy; after Do returns
// an error, call the function: false means nothing of the request was written to the connection,
// so the provider cannot have seen it and sending it again is safe. req itself is not changed.
//
// A request counts as sent as soon as writing its headers began. HTTP/2 encodes the headers before
// it writes them to the connection, and a header field may sit in a buffer when the connection
// breaks, so the function can say true for a request that never left this machine, but never false
// for one that did. A connection refused, a failed DNS lookup, a failed TLS handshake and a
// timeout while connecting all happen before any header is written, so they report false.
//
// Through a client whose transport is wrapped in Upstream, the request goes through a copy of the
// transport made for it alone, with keep-alives off: it dials its own connection, which no other
// request uses and which is closed once the request failed or its response body is closed.
//
// A trace that is already on req's context keeps working: both traces are called.
//
// In a generate, count or endpoint handler, a timeout that cuts a tracked request after it may
// have been written does not make the handler's error a retryable timeout: the error the handler
// returns stands, so a request the upstream may have run is not sent to another account.
func TrackSend(req *http.Request) (*http.Request, func() bool) {
	ctx, sent := TrackSendContext(req.Context())
	return req.WithContext(ctx), sent
}

// TrackSendContext does what TrackSend does for every request made with the returned context,
// each on its own connection. The function it returns reports whether any of those requests may
// have been written.
func TrackSendContext(ctx context.Context) (context.Context, func() bool) {
	var sent atomic.Bool
	mark := func() { sent.Store(true) }
	trace := &httptrace.ClientTrace{
		WroteHeaderField: func(string, []string) { mark() },
		WroteHeaders:     mark,
		WroteRequest:     func(httptrace.WroteRequestInfo) { mark() },
	}
	ctx = context.WithValue(httptrace.WithClientTrace(ctx, trace), newConnKey{}, true)
	return context.WithValue(ctx, sentKey{}, &sent), sent.Load
}

type sentKey struct{}

func mayHaveSent(ctx context.Context) bool {
	sent, _ := ctx.Value(sentKey{}).(*atomic.Bool)
	return sent != nil && sent.Load()
}

type newConnKey struct{}

func wantsNewConn(ctx context.Context) bool {
	return ctx.Value(newConnKey{}) != nil
}
