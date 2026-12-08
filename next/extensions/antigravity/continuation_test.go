package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func legFrame(text, extra, usage string) string {
	t, _ := json.Marshal(text)
	return fmt.Sprintf(`data: {"response": {"candidates": [{"content": {"role": "model","parts": [{"text": %s}]}%s}],"usageMetadata": %s,"modelVersion": "gemini-4-argon","responseId": "leg"},"traceId": "agtest-trace","metadata": {}}`+"\n\n", t, extra, usage)
}

func endFrame(extra, usage string) string {
	return fmt.Sprintf(`data: {"response": {"candidates": [{"content": {"role": "model","parts": [{"thoughtSignature": "sig","text": ""}]}%s}],"usageMetadata": %s,"modelVersion": "gemini-4-argon","responseId": "leg"},"traceId": "agtest-trace","metadata": {}}`+"\n\n", extra, usage)
}

var (
	firstLeg = legFrame("Hello", "", `{"promptTokenCount": 100,"candidatesTokenCount": 1,"thoughtsTokenCount": 40,"totalTokenCount": 141}`) +
		endFrame(`,"finishReason": "CONTINUATION","continuationToken": "tok-1"`, `{"promptTokenCount": 100,"candidatesTokenCount": 2,"thoughtsTokenCount": 50,"totalTokenCount": 152}`)
	secondLeg = legFrame(" world", `,"continuationToken": "tok-2a"`, `{"promptTokenCount": 120,"candidatesTokenCount": 1,"totalTokenCount": 121}`) +
		endFrame(`,"finishReason": "STOP","continuationToken": "tok-2b"`, `{"promptTokenCount": 120,"candidatesTokenCount": 3,"thoughtsTokenCount": 5,"totalTokenCount": 128}`)
)

type legReply func(w http.ResponseWriter)

func runLegs(t *testing.T, replies ...legReply) ([]agtest.Request, collect, error) {
	t.Helper()
	srv := agtest.New(t)
	calls := 0
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		replies[min(calls, len(replies)-1)](w)
		calls++
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "legs", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	req := llm.Request{Model: "gemini-2.5-flash", Stream: true,
		Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"write a lot"}]}]}`)}}
	var got collect
	err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &got)
	var generated []agtest.Request
	for _, r := range srv.Requests() {
		if strings.Contains(r.Path, "GenerateContent") {
			generated = append(generated, r)
		}
	}
	return generated, got, err
}

func continuationTokenOf(t *testing.T, body []byte) (string, map[string]any) {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	inner, _ := env["request"].(map[string]any)
	token, _ := inner["continuationToken"].(string)
	delete(inner, "continuationToken")
	return token, env
}

func replyText(events []llm.Event) (string, int) {
	var text strings.Builder
	signatures := 0
	for _, ev := range events {
		switch {
		case ev.Type == llm.EventTextDelta:
			text.WriteString(ev.Delta)
		case ev.Type == llm.EventItemEnd && ev.Opaque != nil && ev.Opaque.Data == "sig":
			signatures++
		}
	}
	return text.String(), signatures
}

func finishOfReply(t *testing.T, events []llm.Event) llm.Event {
	t.Helper()
	var finishes []llm.Event
	for _, ev := range events {
		if ev.Type == llm.EventFinish {
			finishes = append(finishes, ev)
		}
	}
	if len(finishes) != 1 {
		t.Fatalf("%d finish events, want 1", len(finishes))
	}
	return finishes[0]
}

func TestLongReplyContinuesInOneReply(t *testing.T) {
	sent, got, err := runLegs(t, sse(firstLeg), sse(secondLeg))
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 {
		t.Fatalf("%d upstream calls, want 2", len(sent))
	}
	first, firstEnv := continuationTokenOf(t, sent[0].Body)
	second, secondEnv := continuationTokenOf(t, sent[1].Body)
	if first != "" || second != "tok-1" {
		t.Errorf("continuation tokens sent %q then %q, want none then tok-1", first, second)
	}
	if !reflect.DeepEqual(firstEnv, secondEnv) {
		t.Errorf("the second leg's envelope differs from the first beyond the token:\n%v\n%v", firstEnv, secondEnv)
	}
	if sent[1].Path != sent[0].Path {
		t.Errorf("second leg went to %s, first to %s", sent[1].Path, sent[0].Path)
	}
	text, signatures := replyText(got.events)
	if text != "Hello world" || signatures != 2 {
		t.Errorf("reply %q with %d signatures, want %q with each leg's signature", text, signatures, "Hello world")
	}
	starts := 0
	for _, ev := range got.events {
		if ev.Type == llm.EventResponseStart {
			starts++
		}
		if strings.Contains(string(ev.Raw), "continuationToken") || strings.Contains(string(ev.Raw), "CONTINUATION") {
			t.Errorf("a frame passed on still carries the continuation: %s", ev.Raw)
		}
	}
	if starts != 1 {
		t.Errorf("%d response starts, want 1", starts)
	}
	fin := finishOfReply(t, got.events)
	if fin.Finish.Reason != llm.FinishStop {
		t.Errorf("finish %v, want stop", fin.Finish)
	}
	u := fin.Usage
	if u == nil || *u.InputTokens != 220 || *u.OutputTokens != 60 || *u.ReasoningTokens != 55 {
		t.Errorf("usage %+v, want both legs added: input 220, output 60, reasoning 55", u)
	}
}

func TestContinuationStopsWhenTheBudgetIsSpent(t *testing.T) {
	spent := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"code":400,"message":"The output budget max_output_tokens has already been exhausted.","status":"INVALID_ARGUMENT"}}`)
	}
	sent, got, err := runLegs(t, sse(firstLeg), spent)
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 {
		t.Fatalf("%d upstream calls, want 2", len(sent))
	}
	if text, _ := replyText(got.events); text != "Hello" {
		t.Errorf("reply %q, want %q", text, "Hello")
	}
	if fin := finishOfReply(t, got.events); fin.Finish.Reason != llm.FinishLength || fin.Finish.RawReason != "MAX_TOKENS" {
		t.Errorf("finish %+v, want length (MAX_TOKENS)", fin.Finish)
	}
}

func TestContinuationLegFailureEndsTheReply(t *testing.T) {
	failed := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":{"code":500,"message":"Internal error encountered.","status":"INTERNAL"}}`)
	}
	sent, got, err := runLegs(t, sse(firstLeg), failed)
	e := asLLMError(err)
	if e == nil || e.Code != llm.CodeUpstream || e.Retryable {
		t.Fatalf("got %v, want a non-retryable upstream error", err)
	}
	if e.Usage == nil || *e.Usage.InputTokens != 100 || *e.Usage.OutputTokens != 52 {
		t.Errorf("error usage %+v, want the first leg's (input 100, output 52)", e.Usage)
	}
	if len(sent) != 2 {
		t.Errorf("%d upstream calls, want 2", len(sent))
	}
	if text, _ := replyText(got.events); text != "Hello" {
		t.Errorf("reply before the error %q, want %q", text, "Hello")
	}
}

func TestContinuationLegRetriesOnlyWithTheServersDelay(t *testing.T) {
	overloaded := func(after string) legReply {
		return func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			if after != "" {
				w.Header().Set("Retry-After", after)
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"error":{"code":503,"message":"No capacity available for model on the server","status":"UNAVAILABLE"}}`)
		}
	}
	for _, c := range []struct {
		name    string
		replies []legReply
		calls   int
		text    string
		code    string
	}{
		{"with a delay", []legReply{sse(firstLeg), overloaded("1"), sse(secondLeg)}, 3, "Hello world", ""},
		{"without a delay", []legReply{sse(firstLeg), overloaded(""), sse(secondLeg)}, 2, "Hello", llm.CodeUnavailable},
		{"with too long a delay", []legReply{sse(firstLeg), overloaded("30"), sse(secondLeg)}, 2, "Hello", llm.CodeUnavailable},
		{"at most three tries", []legReply{sse(firstLeg), overloaded("1")}, 4, "Hello", llm.CodeUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			sent, got, err := runLegs(t, c.replies...)
			code := ""
			if e := asLLMError(err); e != nil {
				code = e.Code
			} else if err != nil {
				t.Fatal(err)
			}
			text, _ := replyText(got.events)
			if len(sent) != c.calls || code != c.code || text != c.text {
				t.Errorf("%d calls, error %q, reply %q; want %d, %q, %q", len(sent), code, text, c.calls, c.code, c.text)
			}
		})
	}
}

func TestContinuationLegsAreCapped(t *testing.T) {
	sent, got, err := runLegs(t, sse(firstLeg))
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != maxLegs {
		t.Errorf("%d upstream calls, want %d", len(sent), maxLegs)
	}
	if text, _ := replyText(got.events); text != strings.Repeat("Hello", maxLegs) {
		t.Errorf("reply %q", text)
	}
	if fin := finishOfReply(t, got.events); fin.Finish.Reason != llm.FinishLength {
		t.Errorf("finish %+v, want length", fin.Finish)
	}
}

func TestContinuationTokenNotAtTheEndIsNotFollowed(t *testing.T) {
	early := legFrame("Hel", `,"finishReason": "CONTINUATION","continuationToken": "tok-1"`, agtest.Usage) +
		legFrame("lo", `,"finishReason": "STOP"`, agtest.Usage)
	sent, got, err := runLegs(t, sse(early), sse(secondLeg))
	if len(sent) != 1 {
		t.Errorf("%d upstream calls, want 1", len(sent))
	}
	if text, _ := replyText(got.events); !strings.HasPrefix(text, "Hel") || strings.Contains(text, "world") {
		t.Errorf("reply %q (error %v)", text, err)
	}
}

func TestContinuationFrameFollowedByMoreEndsAsBefore(t *testing.T) {
	trailing := legFrame("Hello", "", agtest.Usage) +
		endFrame(`,"finishReason": "CONTINUATION","continuationToken": "tok-1"`, agtest.Usage) +
		`data: {"response": {"candidates": [{"content": {"role": "model","parts": [{"text": ""}]}}],"usageMetadata": ` + agtest.Usage + `}}` + "\n\n"
	sent, got, err := runLegs(t, sse(trailing), sse(secondLeg))
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Errorf("%d upstream calls, want 1", len(sent))
	}
	if fin := finishOfReply(t, got.events); fin.Finish.Reason != llm.FinishLength || fin.Finish.RawReason != "CONTINUATION" {
		t.Errorf("finish %+v, want length (CONTINUATION)", fin.Finish)
	}
}

func TestLegBrokenAfterItsLastFrameReportsItsUsage(t *testing.T) {
	broken := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, firstLeg)
		w.(http.Flusher).Flush()
		hangUp(w)
	}
	_, got, err := runLegs(t, broken, sse(secondLeg))
	e := asLLMError(err)
	if e == nil || e.Usage == nil || *e.Usage.OutputTokens != 52 {
		t.Fatalf("got %v with usage %+v, want an error with the whole leg's usage (output 52)", err, e)
	}
	if _, signatures := replyText(got.events); signatures != 1 {
		t.Errorf("%d signatures passed on, want the leg's one", signatures)
	}
}

func TestQuotaErrorOnALaterLegIsNotABudgetStop(t *testing.T) {
	quota := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"code":429,"message":"Your quota has already been exhausted.","status":"RESOURCE_EXHAUSTED"}}`)
	}
	_, _, err := runLegs(t, sse(firstLeg), quota)
	if e := asLLMError(err); e == nil || (e.Code != llm.CodeRateLimit && e.Code != llm.CodeQuota) {
		t.Fatalf("got %v, want the quota error", err)
	}
}
