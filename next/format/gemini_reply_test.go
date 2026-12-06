package format_test

import (
	"encoding/json"
	"regexp"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

var chatFinish = regexp.MustCompile(`"finish_reason":"([^"]*)"`)

func TestGeminiFinishReasonsReachClientsAsTheirOwnValues(t *testing.T) {
	cases := []struct{ gemini, chat, responses, messages string }{
		{"STOP", "stop", "completed", "end_turn"},
		{"MAX_TOKENS", "length", "max_output_tokens", "max_tokens"},
		{"CONTINUATION", "length", "max_output_tokens", "max_tokens"},
		{"SAFETY", "content_filter", "content_filter", "refusal"},
		{"IMAGE_RECITATION", "content_filter", "content_filter", "refusal"},
		{"ESCALATION", "content_filter", "content_filter", "refusal"},
		{"PUP_LIMITED_DISABLED", "content_filter", "content_filter", "refusal"},
		{"OTHER", "stop", "completed", "end_turn"},
		{"NO_IMAGE", "stop", "completed", "end_turn"},
		{"IMAGE_OTHER", "stop", "completed", "end_turn"},
		{"UNEXPECTED_TOOL_CALL", "stop", "completed", "end_turn"},
		{"TOO_MANY_TOOL_CALLS", "stop", "completed", "end_turn"},
		{"MISSING_THOUGHT_SIGNATURE", "stop", "completed", "end_turn"},
		{"MALFORMED_RESPONSE", "stop", "completed", "end_turn"},
		{"A_LATER_REASON", "stop", "completed", "end_turn"},
	}
	for _, c := range cases {
		t.Run(c.gemini, func(t *testing.T) {
			events, _ := candGeminiStream(t, `{"candidates":[{"index":0,"content":{"parts":[{"text":"A"}]},"finishReason":"`+c.gemini+`"},
				{"index":1,"content":{"parts":[{"text":"B"}]},"finishReason":"`+c.gemini+`"}]}`)

			_, chat := chatReply(t, events)
			for name, body := range map[string]string{"Chat reply": chat, "Chat stream": chatStream(t, events)} {
				var got []string
				for _, m := range chatFinish.FindAllStringSubmatch(body, -1) {
					got = append(got, m[1])
				}
				if !slices.Equal(got, []string{c.chat, c.chat}) {
					t.Errorf("%s finish reasons = %v, want %s for both choices", name, got, c.chat)
				}
			}

			responses := openairesponses.NewAggregator(llm.Request{Model: "gemini-test"})
			messages := anthropicmessages.NewAggregator()
			for _, e := range events {
				responses.Add(e)
				messages.Add(e)
			}
			body, err := responses.Response()
			if err != nil {
				t.Fatal(err)
			}
			var r struct {
				Status            string `json:"status"`
				IncompleteDetails *struct {
					Reason string `json:"reason"`
				} `json:"incomplete_details"`
			}
			if err := json.Unmarshal(body, &r); err != nil {
				t.Fatal(err)
			}
			status := r.Status
			if r.IncompleteDetails != nil {
				status = r.IncompleteDetails.Reason
			}
			if status != c.responses {
				t.Errorf("Responses status = %s, want %s", status, c.responses)
			}
			body, err = messages.Response()
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				StopReason string `json:"stop_reason"`
			}
			if err := json.Unmarshal(body, &m); err != nil {
				t.Fatal(err)
			}
			if m.StopReason != c.messages {
				t.Errorf("Messages stop_reason = %s, want %s", m.StopReason, c.messages)
			}
		})
	}
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestGeminiAudioTranscriptionIsTheReplyText(t *testing.T) {
	events, losses := candGeminiStream(t,
		`{"candidates":[{"index":0,"content":{"parts":[{"audioTranscription":{"text":"hello "}}]}},{"index":1,"content":{"parts":[{"audioTranscription":{"text":"other"}}]}}]}`,
		`{"candidates":[{"index":0,"content":{"parts":[{"audio_transcription":{"text":"world"}}]},"finishReason":"STOP"},{"index":1,"finishReason":"STOP"}]}`)
	got, body := chatReply(t, events)
	if len(got.Choices) != 2 || text(got.Choices[0].Message.Content) != "hello world" || text(got.Choices[1].Message.Content) != "other" {
		t.Fatalf("Chat reply = %s", body)
	}
	if len(losses) != 0 {
		t.Errorf("losses = %+v, want none", losses)
	}
}

func TestGeminiTranscriptBesideOtherContentIsReported(t *testing.T) {
	events, losses := candGeminiStream(t, `{"candidates":[{"content":{"parts":[
		{"text":"said","audioTranscription":{"text":"heard"}},
		{"inlineData":{"mimeType":"audio/L16","data":"AAAA"},"audioTranscription":{"text":"spoken"}}]},"finishReason":"STOP"}]}`)
	got, body := chatReply(t, events)
	if text(got.Choices[0].Message.Content) != "said" {
		t.Fatalf("Chat reply = %s", body)
	}
	for _, path := range []string{"candidates[0].content.parts[0].audioTranscription", "candidates[0].content.parts[1].audioTranscription"} {
		if !candHasLoss(losses, path) {
			t.Errorf("losses = %+v, want %s", losses, path)
		}
	}
}
