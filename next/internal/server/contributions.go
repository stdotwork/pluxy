package server

import (
	"bytes"
	"context"
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
)

func (g *Generation) bodyPhase(r *http.Request, entry contrib.Entry, format string, body []byte) (*http.Request, []byte, *llm.Error) {
	r, t := requestTrace(r)
	r = r.WithContext(contrib.WithInfo(r.Context(), &contrib.Info{ID: t.id, Entry: entry, Format: format, Size: len(body), Header: r.Header}))
	b := contrib.Body{Entry: entry, Format: format, HTTP: r, Bytes: body}
	e := g.Contributions.Body(r.Context(), &b)
	switch {
	case e != nil && e.RefusedBy != "":
		keepBody(r, nil)
	case !bytes.Equal(b.Bytes, body):
		keepBody(r, b.Bytes)
	}
	return r, b.Bytes, e
}

func (g *Generation) requestPhase(ctx context.Context, r *http.Request, entry contrib.Entry, format string, req *llm.Request) *llm.Error {
	if in := contrib.InfoOf(ctx); in != nil {
		in.Model, in.Stream = req.Model, req.Stream
	}
	return g.Contributions.Request(ctx, &contrib.Request{Entry: entry, Format: format, HTTP: r, LLM: req})
}

const refusedByHeader = "X-Pluxy-Refused-By"

func (g *Generation) replyPhase(ctx context.Context, r *http.Request, entry contrib.Entry, model string, s Stream) Stream {
	if in := contrib.InfoOf(ctx); in != nil && in.Model == "" {
		in.Model = model
	}
	rep := &contrib.Reply{Entry: entry, HTTP: r, Model: model}
	if edit := g.Contributions.ReplyEdit(ctx, rep); edit != nil {
		s = &editedStream{Stream: s, edit: edit}
	}
	if tap := g.Contributions.Reply(ctx, rep); tap != nil {
		s = &tappedStream{Stream: s, tap: tap}
	}
	return s
}

type editedStream struct {
	Stream
	edit  contrib.Edit
	queue []llm.Event
	done  bool
}

func (s *editedStream) Next() llm.Event {
	for len(s.queue) == 0 {
		if s.done {
			return llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal, Message: "the reply was read past its end"}}
		}
		ev := s.Stream.Next()
		s.edit(ev, s.push)
		if ev.Terminal() {
			s.done = true
			if len(s.queue) == 0 {
				return ev
			}
		}
	}
	ev := s.queue[0]
	s.queue = s.queue[1:]
	if ev.Terminal() {
		s.queue, s.done = nil, true
	}
	return ev
}

func (s *editedStream) push(ev llm.Event) { s.queue = append(s.queue, ev) }

type tappedStream struct {
	Stream
	tap func(llm.Event)
}

func (s *tappedStream) Next() llm.Event {
	ev := s.Stream.Next()
	s.tap(ev)
	return ev
}
