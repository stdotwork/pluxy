package server

import (
	"bytes"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/wirecase"
)

type replyModelStream struct {
	Stream
	model string
}

func (s replyModelStream) Next() llm.Event { return withReplyModel(s.Stream.Next(), s.model) }

func withReplyModel(ev llm.Event, model string) llm.Event {
	if ev.Response != nil {
		r := *ev.Response
		r.Model = model
		ev.Response = &r
	}
	ev.Raw = route.ReplyRenamed(ev.Raw, model)
	if ev.Error != nil && len(ev.Error.Raw) > 0 {
		e := *ev.Error
		e.Raw = route.ReplyRenamed(e.Raw, model)
		ev.Error = &e
	}
	return ev
}

type replyBody struct {
	model     string
	videoBase string
	lines     bool
	held      []byte
	past      bool
}

func newReplyBody(model, videoBase, contentType string) *replyBody {
	lines := wirecase.IsEventStream(contentType)
	if !lines && !wirecase.IsJSON(contentType) || model == "" && (lines || videoBase == "") {
		return nil
	}
	return &replyBody{model: model, videoBase: videoBase, lines: lines}
}

func (b *replyBody) add(piece []byte) []byte {
	if b.past {
		return piece
	}
	b.held = append(b.held, piece...)
	if len(b.held) > MaxResponseBody {
		held := b.held
		b.held, b.past = nil, true
		return held
	}
	end := bytes.LastIndexByte(piece, '\n')
	if !b.lines || end < 0 {
		return nil
	}
	end += len(b.held) - len(piece) + 1
	out := b.renamed(b.held[:end])
	b.held = append([]byte(nil), b.held[end:]...)
	return out
}

func (b *replyBody) rest() []byte {
	if b == nil || len(b.held) == 0 {
		return nil
	}
	out := b.renamed(b.held)
	b.held = nil
	return out
}

func (b *replyBody) renamed(data []byte) []byte {
	if !b.lines {
		if b.model != "" {
			data = route.ReplyRenamed(data, b.model)
		}
		if b.videoBase != "" {
			data = videoURLsAtCore(data, b.videoBase)
		}
		return data
	}
	var out []byte
	for line := range bytes.Lines(data) {
		if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			out = append(append(out, "data:"...), route.ReplyRenamed(value, b.model)...)
		} else {
			out = append(out, line...)
		}
	}
	return out
}
