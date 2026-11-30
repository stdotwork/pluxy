package server

import (
	"bytes"
	"context"
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
)

func (g *Generation) bodyPhase(r *http.Request, entry contrib.Entry, format string, body []byte) ([]byte, *llm.Error) {
	b := contrib.Body{Entry: entry, Format: format, HTTP: r, Bytes: body}
	e := g.Contributions.Body(r.Context(), &b)
	if !bytes.Equal(b.Bytes, body) {
		keepBody(r, b.Bytes)
	}
	return b.Bytes, e
}

func (g *Generation) requestPhase(ctx context.Context, r *http.Request, entry contrib.Entry, format string, req *llm.Request, transcript bool) *llm.Error {
	rq := contrib.Request{Entry: entry, Format: format, HTTP: r, LLM: req, Transcript: transcript}
	e := g.Contributions.Request(ctx, &rq)
	if rq.Changed {
		req.Native = nil
	}
	return e
}

func (g *Generation) replyPhase(ctx context.Context, r *http.Request, entry contrib.Entry, model string, s Stream) Stream {
	tap := g.Contributions.Reply(ctx, &contrib.Reply{Entry: entry, HTTP: r, Model: model})
	if tap == nil {
		return s
	}
	return &tappedStream{Stream: s, tap: tap}
}

type tappedStream struct {
	Stream
	tap func(llm.Event)
}

func (s *tappedStream) Next() llm.Event {
	ev := s.Stream.Next()
	s.tap(ev)
	return ev
}
