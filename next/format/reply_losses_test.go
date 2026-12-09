package format_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/llm"
)

func sortedLossPaths(losses []llm.Loss) []string {
	if len(losses) == 0 {
		return nil
	}
	out := make([]string, len(losses))
	for i, l := range losses {
		out[i] = l.Path
	}
	slices.Sort(out)
	return out
}

func TestMessagesDocumentedReplyLosses(t *testing.T) {
	docBody := []byte(`{"id":"msg_013Zva2CMHLNnXjNJJKqJ2EF","container":null,"content":[{"citations":null,"text":"Hi! My name is Claude.","type":"text"}],"diagnostics":null,"model":"claude-opus-5-5","role":"assistant","stop_details":null,"stop_reason":"end_turn","stop_sequence":null,"type":"message","usage":{"cache_creation":{"ephemeral_1h_input_tokens":0,"ephemeral_5m_input_tokens":0},"cache_creation_input_tokens":2051,"cache_read_input_tokens":2051,"inference_geo":"global","input_tokens":2095,"output_tokens":503,"output_tokens_details":{"thinking_tokens":0},"server_tool_use":{"web_fetch_requests":2,"web_search_requests":0},"service_tier":"standard","speed":"standard"}}`)

	evs, decLosses, err := anthropicmessages.DecodeResponseLosses(docBody, true)
	if err != nil {
		t.Fatalf("DecodeResponseLosses: %v", err)
	}
	if len(decLosses) != 0 {
		t.Fatalf("decode losses = %+v, want none", decLosses)
	}
	evs = roundTripEvents(t, evs)

	want := []string{
		"usage.inference_geo",
		"usage.server_tool_use.web_fetch_requests",
		"usage.service_tier",
		"usage.speed",
	}

	_, aggLosses := renderResponsesAgg(t, evs)
	if got := sortedLossPaths(aggLosses); !reflect.DeepEqual(got, want) {
		t.Errorf("responses agg losses = %v, want %v", got, want)
	}

	_, streamLosses := renderResponsesStream(t, evs)
	if got := sortedLossPaths(streamLosses); !reflect.DeepEqual(got, want) {
		t.Errorf("responses stream losses = %v, want %v", got, want)
	}

	minBody := []byte(`{"id":"msg_01","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":6}}`)
	minEvs, minDecLosses, err := anthropicmessages.DecodeResponseLosses(minBody, true)
	if err != nil {
		t.Fatalf("minimal DecodeResponseLosses: %v", err)
	}
	if len(minDecLosses) != 0 {
		t.Fatalf("minimal decode losses = %+v, want none", minDecLosses)
	}
	minEvs = roundTripEvents(t, minEvs)

	respAgg, respAggLosses := renderResponsesAgg(t, minEvs)
	if len(respAggLosses) != 0 {
		t.Errorf("minimal responses agg losses = %+v, want none", respAggLosses)
	}
	usage, ok := respAgg["usage"].(map[string]any)
	if !ok {
		t.Fatalf("minimal responses usage = %T, want object", respAgg["usage"])
	}
	if int(usage["input_tokens"].(float64)) != 12 || int(usage["output_tokens"].(float64)) != 6 {
		t.Errorf("minimal responses usage = %+v, want input_tokens=12 output_tokens=6", usage)
	}
	msg := respAgg["output"].([]any)[0].(map[string]any)
	part := msg["content"].([]any)[0].(map[string]any)
	if part["text"] != "hi" {
		t.Errorf("minimal responses text = %v, want hi", part["text"])
	}

	_, respStreamLosses := renderResponsesStream(t, minEvs)
	if len(respStreamLosses) != 0 {
		t.Errorf("minimal responses stream losses = %+v, want none", respStreamLosses)
	}

	chatAgg := openaichat.NewAggregator()
	for _, ev := range minEvs {
		chatAgg.Add(ev)
	}
	if _, err := chatAgg.Response(); err != nil {
		t.Fatalf("minimal chat agg: %v", err)
	}
	if len(chatAgg.Losses()) != 0 {
		t.Errorf("minimal chat agg losses = %+v, want none", chatAgg.Losses())
	}

	_, gemLosses := renderGeminiAgg(t, minEvs)
	if len(gemLosses) != 0 {
		t.Errorf("minimal gemini agg losses = %+v, want none", gemLosses)
	}
}

func TestMessagesStreamThinkingToResponsesNoLosses(t *testing.T) {
	evs := decodeMessagesStream(t, []string{
		`{"type":"message_start","message":{"id":"msg_t1","type":"message","role":"assistant","model":"claude-opus-4-6","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"ping"}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step 1"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_abc"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"done"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":8}}`,
		`{"type":"message_stop"}`,
	})

	_, aggLosses := renderResponsesAgg(t, evs)
	if len(aggLosses) != 0 {
		t.Errorf("responses agg losses = %+v, want none", aggLosses)
	}
	_, streamLosses := renderResponsesStream(t, evs)
	if len(streamLosses) != 0 {
		t.Errorf("responses stream losses = %+v, want none", streamLosses)
	}
}

func TestMessagesRedactedThinkingToResponsesLoss(t *testing.T) {
	nonStreamBody := []byte(`{"id":"msg_r1","type":"message","role":"assistant","model":"m","content":[{"type":"redacted_thinking","data":"abc"},{"type":"text","text":"hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":4}}`)
	nonStreamEvs, err := anthropicmessages.DecodeResponse(nonStreamBody, true)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	nonStreamEvs = roundTripEvents(t, nonStreamEvs)

	streamEvs := decodeMessagesStream(t, []string{
		`{"type":"message_start","message":{"id":"msg_r1","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"redacted_thinking","data":"abc"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hi"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":4}}`,
		`{"type":"message_stop"}`,
	})

	want := []string{"content.redacted_thinking"}
	for _, mode := range []struct {
		name string
		evs  []llm.Event
	}{
		{"nonstream", nonStreamEvs},
		{"stream", streamEvs},
	} {
		t.Run(mode.name, func(t *testing.T) {
			_, aggLosses := renderResponsesAgg(t, mode.evs)
			if got := sortedLossPaths(aggLosses); !reflect.DeepEqual(got, want) {
				t.Errorf("responses agg losses = %v, want %v", got, want)
			}
			_, streamLosses := renderResponsesStream(t, mode.evs)
			if got := sortedLossPaths(streamLosses); !reflect.DeepEqual(got, want) {
				t.Errorf("responses stream losses = %v, want %v", got, want)
			}
		})
	}
}

func TestGeminiToResponsesAndMessagesNoLosses(t *testing.T) {
	body := []byte(`{"candidates":[{"content":{"parts":[{"text":"hi"}],"role":"model"},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":6,"totalTokenCount":18},"modelVersion":"m","responseId":"r1"}`)
	nonStreamEvs, err := geminigenerate.DecodeResponse(body)
	if err != nil {
		t.Fatalf("gemini DecodeResponse: %v", err)
	}
	nonStreamEvs = roundTripEvents(t, nonStreamEvs)

	streamEvs := decodeGeminiStream(t, []string{
		`{"candidates":[{"content":{"parts":[{"text":"hi "}],"role":"model"},"index":0}],"modelVersion":"m","responseId":"r"}`,
		`{"modelVersion":"m","responseId":"r"}`,
		`{"candidates":[{"content":{"parts":[{"text":"there"}],"role":"model"},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":6,"totalTokenCount":18},"modelVersion":"m","responseId":"r"}`,
	})

	for _, mode := range []struct {
		name string
		evs  []llm.Event
	}{
		{"nonstream", nonStreamEvs},
		{"stream", streamEvs},
	} {
		t.Run(mode.name, func(t *testing.T) {
			if _, losses := renderResponsesAgg(t, mode.evs); len(losses) != 0 {
				t.Errorf("responses agg losses = %+v, want none", losses)
			}
			if _, losses := renderResponsesStream(t, mode.evs); len(losses) != 0 {
				t.Errorf("responses stream losses = %+v, want none", losses)
			}
			if _, losses := renderMessagesAgg(t, mode.evs); len(losses) != 0 {
				t.Errorf("messages agg losses = %+v, want none", losses)
			}
			if _, losses := renderMessagesStream(t, mode.evs); len(losses) != 0 {
				t.Errorf("messages stream losses = %+v, want none", losses)
			}
		})
	}
}

func TestUsageUncarriedAndExtraFieldLosses(t *testing.T) {
	msgBody := []byte(`{"id":"msg_cw","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":6,"cache_creation_input_tokens":10}}`)
	msgEvs, err := anthropicmessages.DecodeResponse(msgBody, true)
	if err != nil {
		t.Fatalf("messages DecodeResponse: %v", err)
	}
	msgEvs = roundTripEvents(t, msgEvs)

	wantCacheWrite := []string{"usage.cache_creation_input_tokens"}
	if _, losses := renderGeminiAgg(t, msgEvs); !reflect.DeepEqual(sortedLossPaths(losses), wantCacheWrite) {
		t.Errorf("gemini agg losses = %v, want %v", sortedLossPaths(losses), wantCacheWrite)
	}
	if _, losses := renderGeminiStream(t, msgEvs); !reflect.DeepEqual(sortedLossPaths(losses), wantCacheWrite) {
		t.Errorf("gemini stream losses = %v, want %v", sortedLossPaths(losses), wantCacheWrite)
	}

	chatBody := []byte(`{"id":"chatcmpl_1","object":"chat.completion","created":1700000000,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":6,"total_tokens":18,"prompt_tokens_details":{"cached_tokens":4,"audio_tokens":5}}}`)
	chatEvs, err := openaichat.DecodeResponse(chatBody)
	if err != nil {
		t.Fatalf("chat DecodeResponse: %v", err)
	}
	chatEvs = roundTripEvents(t, chatEvs)

	wantAudio := []string{"usage.prompt_tokens_details.audio_tokens"}
	if _, losses := renderResponsesAgg(t, chatEvs); !reflect.DeepEqual(sortedLossPaths(losses), wantAudio) {
		t.Errorf("responses agg losses = %v, want %v", sortedLossPaths(losses), wantAudio)
	}
	if _, losses := renderResponsesStream(t, chatEvs); !reflect.DeepEqual(sortedLossPaths(losses), wantAudio) {
		t.Errorf("responses stream losses = %v, want %v", sortedLossPaths(losses), wantAudio)
	}
}
