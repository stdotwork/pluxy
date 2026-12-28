package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestCompactionTurnReportsLosses(t *testing.T) {
	loss := llm.Loss{Path: "reasoning.effort", Kind: llm.LossApproximated, Detail: "sent high"}
	compact := func(_ context.Context, _ Call, reply *CompactionReply) error {
		tr := &llm.Translation{From: llm.FormatOpenAIResponsesCompact, To: llm.FormatOpenAIResponsesCompact, Passthrough: true, Losses: []llm.Loss{loss}}
		info := &llm.ResponseInfo{Format: llm.FormatOpenAIResponsesCompact, Translation: tr, Raw: json.RawMessage(`{"content_type":"application/json"}`)}
		if err := reply.Send(llm.Event{Type: llm.EventResponseStart, Response: info}); err != nil {
			return err
		}
		if err := reply.Body(`{"id":"cmp_1","object":"response.compaction","model":"m","output":[{"type":"compaction","id":"cmp_1","encrypted_content":"opaque"}]}`); err != nil {
			return err
		}
		return reply.Finish(llm.Finish{Reason: llm.FinishStop}, &llm.Usage{InputTokens: new(int64(144))})
	}
	generate := func(ctx context.Context, call Call, out *Stream) error {
		_, err := CompactionTurn(ctx, call, out, compact)
		return err
	}
	socket, stdin, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Generate: generate})
	defer stdin.Close()
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			body := fmt.Sprintf(`{"model":"m","stream":%t,"input":[{"role":"user","content":"hi"},{"type":"compaction_trigger"}]}`, stream)
			req := &llm.Request{Model: "m", Stream: stream, Native: &llm.Native{Format: llm.FormatOpenAIResponses, Body: json.RawMessage(body)}}
			evs := callEvents(t, socket, protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpGenerate, Account: &protocol.Account{ID: "a"}, Request: req})
			start, finish := evs[0], evs[len(evs)-1]
			if start.Type != llm.EventResponseStart || start.Response == nil || start.Response.ID != "cmp_1" || start.Response.Format != llm.FormatOpenAIResponses {
				t.Fatalf("rebuilt start = %+v", start)
			}
			if tr := start.Response.Translation; tr == nil || tr.From != llm.FormatOpenAIResponses || tr.To != llm.FormatOpenAIResponsesCompact || tr.Passthrough || !slices.Equal(tr.Losses, []llm.Loss{loss}) {
				t.Errorf("translation = %+v, want one effort approximation on Responses translated to compact", tr)
			}
			if finish.Type != llm.EventFinish || finish.Usage == nil || finish.Usage.InputTokens == nil || *finish.Usage.InputTokens != 144 {
				t.Errorf("finish = %+v, want 144 input tokens", finish)
			}
		})
	}
}
