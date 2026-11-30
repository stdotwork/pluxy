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

func mergedBody(t *testing.T, chunks ...string) map[string]any {
	t.Helper()
	out, _ := aggregateChunks(t, chunks...)
	var body map[string]any
	if err := json.Unmarshal(out, &body); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	return body
}

func TestMergedChunksKeepUsageAgainstLaterEmptyUsage(t *testing.T) {
	first := `{"candidates":[{"content":{"role":"model","parts":[{"text":"Hi"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":20,"candidatesTokenCount":9,"totalTokenCount":29},"promptFeedback":{"blockReason":"SAFETY"},"modelVersion":"m","responseId":"r1"}`
	wantUsage := map[string]any{"promptTokenCount": 20.0, "candidatesTokenCount": 9.0, "totalTokenCount": 29.0}
	for _, c := range []struct{ name, later string }{
		{"empty object", `{"candidates":[],"usageMetadata":{},"modelVersion":"m","responseId":"r1"}`},
		{"zero counts", `{"candidates":[],"usageMetadata":{"promptTokenCount":0,"candidatesTokenCount":0,"totalTokenCount":0},"modelVersion":"m","responseId":"r1"}`},
		{"null", `{"candidates":[],"usageMetadata":null,"modelVersion":"m","responseId":"r1"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := mergedBody(t, first, c.later)
			if !reflect.DeepEqual(body["usageMetadata"], wantUsage) {
				t.Errorf("usageMetadata = %v, want %v", body["usageMetadata"], wantUsage)
			}
			cands, _ := body["candidates"].([]any)
			if len(cands) != 1 {
				t.Fatalf("candidates = %v, want the one from the first chunk", body["candidates"])
			}
			cand, _ := cands[0].(map[string]any)
			if cand["finishReason"] != "STOP" {
				t.Errorf("finishReason = %v, want STOP", cand["finishReason"])
			}
			if !reflect.DeepEqual(body["promptFeedback"], map[string]any{"blockReason": "SAFETY"}) {
				t.Errorf("promptFeedback = %v, want the SAFETY block reason", body["promptFeedback"])
			}
		})
	}

	t.Run("later counts replace", func(t *testing.T) {
		body := mergedBody(t, first, `{"candidates":[],"usageMetadata":{"promptTokenCount":20,"candidatesTokenCount":15,"totalTokenCount":35},"modelVersion":"m","responseId":"r1"}`)
		want := map[string]any{"promptTokenCount": 20.0, "candidatesTokenCount": 15.0, "totalTokenCount": 35.0}
		if !reflect.DeepEqual(body["usageMetadata"], want) {
			t.Errorf("usageMetadata = %v, want %v", body["usageMetadata"], want)
		}
	})

	t.Run("counts replace initial zeros", func(t *testing.T) {
		body := mergedBody(t,
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"Hi"}]},"index":0}],"usageMetadata":{"promptTokenCount":0,"candidatesTokenCount":0,"totalTokenCount":0},"modelVersion":"m","responseId":"r1"}`,
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"!"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":5,"totalTokenCount":17},"modelVersion":"m","responseId":"r1"}`)
		want := map[string]any{"promptTokenCount": 12.0, "candidatesTokenCount": 5.0, "totalTokenCount": 17.0}
		if !reflect.DeepEqual(body["usageMetadata"], want) {
			t.Errorf("usageMetadata = %v, want %v", body["usageMetadata"], want)
		}
	})
}

func candidateTexts(t *testing.T, body map[string]any) map[int]string {
	t.Helper()
	out := map[int]string{}
	cands, _ := body["candidates"].([]any)
	for _, c := range cands {
		cand, _ := c.(map[string]any)
		idx, _ := cand["index"].(float64)
		content, _ := cand["content"].(map[string]any)
		parts, _ := content["parts"].([]any)
		for _, p := range parts {
			part, _ := p.(map[string]any)
			text, _ := part["text"].(string)
			out[int(idx)] += text
		}
	}
	return out
}

func TestMergedChunksReadAMissingIndexAsTheDecoderDoes(t *testing.T) {
	for _, c := range []struct {
		name   string
		chunks []string
		want   map[int]string
	}{
		{
			"omitted index after another candidate is candidate 0",
			[]string{
				`{"candidates":[{"index":1,"content":{"parts":[{"text":"one"}]}},{"content":{"parts":[{"text":"zero"}]}}]}`,
				`{"candidates":[{"index":1,"finishReason":"STOP","content":{"parts":[{"text":"!"}]}},{"finishReason":"STOP","content":{"parts":[{"text":"?"}]}}]}`,
			},
			map[int]string{1: "one!", 0: "zero?"},
		},
		{
			"omitted index first, index 1 second",
			[]string{
				`{"candidates":[{"content":{"parts":[{"text":"A"}]}},{"index":1,"content":{"parts":[{"text":"B"}]}}]}`,
				`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"a"}]}},{"index":1,"finishReason":"STOP","content":{"parts":[{"text":"b"}]}}]}`,
			},
			map[int]string{0: "Aa", 1: "Bb"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := candidateTexts(t, mergedBody(t, c.chunks...))
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("candidate texts = %v, want %v", got, c.want)
			}
		})
	}
}

func TestMergedChunksKeepGroundingAgainstLaterPartialGrounding(t *testing.T) {
	first := `{"candidates":[{"content":{"parts":[{"text":"a"}]},"index":0,"groundingMetadata":{"webSearchQueries":["q"],"groundingChunks":[{"web":{"uri":"https://example.com/a","title":"A"}}],"groundingSupports":[{"segment":{"endIndex":1},"groundingChunkIndices":[0]}]}}]}`
	later := `{"candidates":[{"content":{"parts":[{"text":"b"}]},"index":0,"finishReason":"STOP","groundingMetadata":{"webSearchQueries":["only-later"]}}]}`
	body := mergedBody(t, first, later)
	cands, _ := body["candidates"].([]any)
	if len(cands) != 1 {
		t.Fatalf("candidates = %v", body["candidates"])
	}
	cand, _ := cands[0].(map[string]any)
	gm, _ := cand["groundingMetadata"].(map[string]any)
	if gm["groundingChunks"] == nil || gm["groundingSupports"] == nil {
		t.Errorf("groundingMetadata = %v, want the earlier groundingChunks and groundingSupports kept", gm)
	}
	if !reflect.DeepEqual(gm["webSearchQueries"], []any{"only-later"}) {
		t.Errorf("webSearchQueries = %v, want the later value", gm["webSearchQueries"])
	}
}

func TestMergedChunksKeepGroundingAgainstALaterEmptyList(t *testing.T) {
	first := `{"candidates":[{"content":{"parts":[{"text":"a"}]},"index":0,"groundingMetadata":{"groundingChunks":[{"web":{"uri":"https://example.com/a"}}]}}]}`
	later := `{"candidates":[{"content":{"parts":[{"text":"b"}]},"index":0,"finishReason":"STOP","groundingMetadata":{"groundingChunks": [ ]}}]}`
	cands, _ := mergedBody(t, first, later)["candidates"].([]any)
	cand, _ := cands[0].(map[string]any)
	gm, _ := cand["groundingMetadata"].(map[string]any)
	if chunks, _ := gm["groundingChunks"].([]any); len(chunks) != 1 {
		t.Errorf("groundingChunks = %v, want the earlier chunk kept", gm["groundingChunks"])
	}
}

func TestMergedChunksJoinCitationsUnderTheUpstreamsOwnNames(t *testing.T) {
	for _, list := range []string{"citationSources", "citations"} {
		t.Run(list, func(t *testing.T) {
			body := mergedBody(t,
				`{"candidates":[{"content":{"parts":[{"text":"a"}]},"index":0,"citationMetadata":{"`+list+`":[{"startIndex":0,"endIndex":1,"uri":"https://example.com/1"}]}}]}`,
				`{"candidates":[{"content":{"parts":[{"text":"b"}]},"index":0,"finishReason":"STOP","citationMetadata":{"`+list+`":[{"startIndex":1,"endIndex":2,"uri":"https://example.com/2"}]}}]}`)
			cands, _ := body["candidates"].([]any)
			cand, _ := cands[0].(map[string]any)
			want := map[string]any{list: []any{
				map[string]any{"startIndex": 0.0, "endIndex": 1.0, "uri": "https://example.com/1"},
				map[string]any{"startIndex": 1.0, "endIndex": 2.0, "uri": "https://example.com/2"},
			}}
			if !reflect.DeepEqual(cand["citationMetadata"], want) {
				t.Errorf("citationMetadata = %v, want %v", cand["citationMetadata"], want)
			}
		})
	}
}
