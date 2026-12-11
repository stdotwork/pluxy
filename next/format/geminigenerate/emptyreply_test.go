package geminigenerate

import (
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestEmptyReplyIsAnError(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"candidates":[]}`,
		`{"usageMetadata":{"promptTokenCount":4,"totalTokenCount":4},"modelVersion":"m","responseId":"r"}`,
		`{"promptFeedback":{"safetyRatings":[]}}`,
	} {
		_, err := DecodeResponse([]byte(body))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUpstream || !strings.Contains(e.Message, "no candidates") {
			t.Errorf("DecodeResponse(%s) = %v, want an upstream error naming no candidates", body, err)
		}
	}
}

func TestEmptyStreamIsAnError(t *testing.T) {
	d := NewStreamDecoder()
	if _, err := d.Decode([]byte(`{"usageMetadata":{"promptTokenCount":4,"totalTokenCount":4},"modelVersion":"m","responseId":"r"}`)); err != nil {
		t.Fatal(err)
	}
	_, err := d.Close()
	var e *llm.Error
	if !errors.As(err, &e) || !strings.Contains(e.Message, "no candidates") || e.Usage == nil || e.Usage.InputTokens == nil || *e.Usage.InputTokens != 4 {
		t.Errorf("Close() = %v, want a no-candidates error carrying the usage", err)
	}
}

func TestBlockedPromptIsNotAnEmptyReply(t *testing.T) {
	events, err := DecodeResponse([]byte(`{"promptFeedback":{"blockReason":"SAFETY"}}`))
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Finish == nil || last.Finish.Reason != llm.FinishContentFilter {
		t.Errorf("finish = %+v, want content_filter", last.Finish)
	}
}
