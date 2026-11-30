package server

import (
	"bytes"
	"context"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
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
	if e := g.Contributions.Request(ctx, &rq); e != nil {
		return e
	}
	if rq.Changed {
		return reencodeNative(req)
	}
	return nil
}

var nativeEncoders = map[string]func(llm.Request) ([]byte, []llm.Loss, error){
	llm.FormatOpenAIChat:        openaichat.EncodeRequest,
	llm.FormatOpenAIResponses:   openairesponses.EncodeRequest,
	llm.FormatAnthropicMessages: anthropicmessages.EncodeRequest,
	llm.FormatGeminiGenerate:    geminigenerate.EncodeRequest,
}

func reencodeNative(req *llm.Request) *llm.Error {
	n := req.Native
	if n == nil {
		return nil
	}
	encode := nativeEncoders[n.Format]
	if encode == nil {
		req.Native = nil
		return nil
	}
	plain := *req
	plain.Native = nil
	body, losses, err := encode(plain)
	if err != nil {
		return &llm.Error{Code: llm.CodeInternal, Message: "an extension changed the request into one that cannot be sent as " + n.Format + ": " + err.Error()}
	}
	if len(losses) > 0 && req.DropPolicy == llm.DropReject {
		dropped := (&llm.Translation{Losses: losses}).DroppedPaths()
		return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Dropped: dropped,
			Message: "an extension's change to the request cannot be carried in " + n.Format + " without dropping " + strings.Join(dropped, ", ")}
	}
	changed := *n
	changed.Body, changed.Parsed = body, nil
	req.Native = &changed
	return nil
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
