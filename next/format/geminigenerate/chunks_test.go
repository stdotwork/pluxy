package geminigenerate

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func aggregateChunks(t *testing.T, chunks ...string) ([]byte, []llm.Loss) {
	t.Helper()
	d := NewStreamDecoder()
	a := NewAggregator()
	for _, c := range chunks {
		evs, err := d.Decode([]byte(c))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			a.Add(ev)
		}
	}
	evs, err := d.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	return out, a.Losses()
}

func TestNativeChunksAreMergedNotRebuilt(t *testing.T) {
	out, losses := aggregateChunks(t,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"thinking ","thought":true}]},"index":0}],"modelVersion":"m","responseId":"r","promptFeedback":{"safetyRatings":[]}}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"done","thought":true},{"functionCall":{"name":"f","args":{"a":1}},"thoughtSignature":"CiQBsig"}]},"index":0}],"modelVersion":"m","responseId":"r"}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"ans"}]},"index":0,"citationMetadata":{"citations":[{"startIndex":0,"endIndex":1}]}}],"modelVersion":"m","responseId":"r"}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"wer"},{"text":"","thoughtSignature":"CiQBend"}]},"finishReason":"STOP","index":0,"safetyRatings":[{"category":"HARM_CATEGORY_HARASSMENT","probability":"NEGLIGIBLE"}],"citationMetadata":{"citations":[{"startIndex":1,"endIndex":2}]}}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5,"promptTokensDetails":[{"modality":"TEXT","tokenCount":3}]},"modelVersion":"m","responseId":"r"}`)
	var got, want any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"candidates":[{"index":0,"finishReason":"STOP",
		"content":{"role":"model","parts":[{"text":"thinking done","thought":true},{"functionCall":{"name":"f","args":{"a":1}},"thoughtSignature":"CiQBsig"},{"text":"answer","thoughtSignature":"CiQBend"}]},
		"safetyRatings":[{"category":"HARM_CATEGORY_HARASSMENT","probability":"NEGLIGIBLE"}],
		"citationMetadata":{"citations":[{"startIndex":0,"endIndex":1},{"startIndex":1,"endIndex":2}]}}],
		"promptFeedback":{"safetyRatings":[]},
		"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5,"promptTokensDetails":[{"modality":"TEXT","tokenCount":3}]},
		"modelVersion":"m","responseId":"r"}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("merged reply:\n%s", out)
	}
	if len(losses) > 0 {
		t.Errorf("losses = %+v, want none", losses)
	}
}

func TestMergedChunksReportTheLogprobsTheyCannotJoin(t *testing.T) {
	_, losses := aggregateChunks(t,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"a"}]},"index":0,"logprobsResult":{"chosenCandidates":[{"token":"a"}]}}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"b"}]},"index":0,"finishReason":"STOP","logprobsResult":{"chosenCandidates":[{"token":"b"}]}}]}`)
	if len(losses) != 1 || losses[0].Path != "candidates[0].logprobsResult" {
		t.Errorf("losses = %+v, want one for the first chunk's logprobs", losses)
	}
}
