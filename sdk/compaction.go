package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"

	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

// CompactionReply receives the reply of an extension's handler for a Responses compaction call
// (llm.FormatOpenAIResponsesCompact), which writes it as a body with the Stream methods or as
// events with Send, and keeps it for CompactionTurn.
type CompactionReply struct {
	stream      *Stream
	body        bytes.Buffer
	usage       *llm.Usage
	translation *llm.Translation
}

func (c *CompactionReply) Send(ev llm.Event) error {
	switch ev.Type {
	case llm.EventResponseStart:
		if ev.Response != nil && ev.Response.Translation != nil {
			tr := ev.Response.Translation
			c.translation = &llm.Translation{From: llm.FormatOpenAIResponses, To: tr.To, Losses: slices.Clone(tr.Losses)}
		}
	case llm.EventNative:
		var chunk string
		if json.Unmarshal(ev.Raw, &chunk) == nil {
			c.body.WriteString(chunk)
		}
	case llm.EventFinish:
		c.usage = ev.Usage
	}
	return nil
}

func (c *CompactionReply) StartBody(string, string) error { return nil }

func (c *CompactionReply) StartReply(string, llm.EndpointReply) error { return nil }

func (c *CompactionReply) Body(chunk string) error {
	c.body.WriteString(chunk)
	return nil
}

func (c *CompactionReply) Finish(_ llm.Finish, usage *llm.Usage) error {
	c.usage = usage
	return nil
}

func (c *CompactionReply) Quota(q *protocol.Quota) { c.stream.Quota(q) }

// CompactionTurn answers call when it is a Responses request that asks for a compaction in the
// same call as a turn (the Codex CLI's remote compaction v2), by the extension's own handler for
// a compaction call, compact, and reports whether it was one. Its reply is the compaction item
// the client expects, streamed when the client asked for a stream. An extension whose upstream
// takes the request as it came does not use it.
func CompactionTurn(ctx context.Context, call Call, out *Stream, compact func(context.Context, Call, *CompactionReply) error) (bool, error) {
	req, ok := openairesponses.CompactionTurn(call.Request)
	if !ok {
		return false, nil
	}
	stream := call.Request.Stream
	call.Request = req
	reply := &CompactionReply{stream: out}
	if err := compact(ctx, call, reply); err != nil {
		return true, err
	}
	events, err := openairesponses.CompactionTurnEvents(reply.body.Bytes(), stream)
	if err != nil {
		return true, err
	}
	for _, ev := range events {
		if ev.Type == llm.EventResponseStart && ev.Response != nil && reply.translation != nil {
			ev.Response.Translation = reply.translation
		}
		if ev.Type == llm.EventFinish && reply.usage != nil {
			ev.Usage = reply.usage
		}
		if err := out.Send(ev); err != nil {
			return true, err
		}
	}
	return true, nil
}
