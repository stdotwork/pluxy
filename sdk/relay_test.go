package sdk

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type frameResult struct {
	events []llm.Event
	err    error
}

type scriptedDecoder struct {
	frames     map[string]frameResult
	decoded    []string
	closeEvent []llm.Event
	closeErr   error
	usage      *llm.Usage
	losses     []llm.Loss
}

func (d *scriptedDecoder) Decode(data []byte) ([]llm.Event, error) {
	d.decoded = append(d.decoded, string(data))
	r := d.frames[string(data)]
	return r.events, r.err
}

func (d *scriptedDecoder) Close() ([]llm.Event, error) { return d.closeEvent, d.closeErr }

func (d *scriptedDecoder) Usage() *llm.Usage { return d.usage }

func (d *scriptedDecoder) Losses() []llm.Loss { return d.losses }

type collector struct {
	events  []llm.Event
	sendErr error
}

func (c *collector) Send(ev llm.Event) error {
	if c.sendErr != nil {
		return c.sendErr
	}
	c.events = append(c.events, ev)
	return nil
}

func sseBody(frames ...string) string {
	var b strings.Builder
	for _, f := range frames {
		b.WriteString("data: " + f + "\n\n")
	}
	return b.String()
}

var (
	progress = llm.Event{Type: llm.EventResponseStart}
	finish   = llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
)

func TestRelayStreamStopsAtTheTerminalEvent(t *testing.T) {
	dec := &scriptedDecoder{frames: map[string]frameResult{
		"a": {events: []llm.Event{progress}},
		"b": {events: []llm.Event{finish}},
		"c": {events: []llm.Event{progress}},
	}}
	out := &collector{}
	if err := RelayStream(context.Background(), strings.NewReader(sseBody("a", "b", "c")), out, dec); err != nil {
		t.Fatal(err)
	}
	if len(out.events) != 2 || out.events[1].Type != llm.EventFinish {
		t.Errorf("sent %v, want the start and the finish", out.events)
	}
	if strings.Join(dec.decoded, ",") != "a,b" {
		t.Errorf("decoded frames %v, want a and b only", dec.decoded)
	}
}

func TestRelayStreamEndOfBody(t *testing.T) {
	t.Run("the decoder accepts it", func(t *testing.T) {
		dec := &scriptedDecoder{frames: map[string]frameResult{"a": {events: []llm.Event{progress}}}, closeEvent: []llm.Event{finish}}
		out := &collector{}
		if err := RelayStream(context.Background(), strings.NewReader(sseBody("a")), out, dec); err != nil {
			t.Fatal(err)
		}
		if len(out.events) != 2 || out.events[1].Type != llm.EventFinish {
			t.Errorf("sent %v, want what Close returned after the start", out.events)
		}
	})
	t.Run("the decoder has nothing more to send", func(t *testing.T) {
		dec := &scriptedDecoder{frames: map[string]frameResult{"a": {events: []llm.Event{progress}}}}
		out := &collector{}
		if err := RelayStream(context.Background(), strings.NewReader(sseBody("a")), out, dec); err != nil {
			t.Fatal(err)
		}
		if len(out.events) != 1 {
			t.Errorf("sent %v, want the one event", out.events)
		}
	})
	t.Run("the decoder refuses it", func(t *testing.T) {
		body := sseBody(`{"type":"response.created","response":{"id":"r","output":[]}}`)
		err := RelayStream(context.Background(), strings.NewReader(body), &collector{}, openairesponses.NewStreamDecoder())
		var e *llm.Error
		if !errors.As(err, &e) || !strings.Contains(e.Message, "ended before the reply finished") {
			t.Errorf("err = %v, want the decoder's error for a stream cut short", err)
		}
	})
}

type brokenBody struct {
	head string
	err  error
}

func (b *brokenBody) Read(p []byte) (int, error) {
	if b.head == "" {
		return 0, b.err
	}
	n := copy(p, b.head)
	b.head = b.head[n:]
	return n, nil
}

func TestRelayStreamBrokenBody(t *testing.T) {
	usage := &llm.Usage{}
	dec := func() *scriptedDecoder {
		return &scriptedDecoder{frames: map[string]frameResult{"a": {events: []llm.Event{progress}}}, usage: usage}
	}
	t.Run("upstream broke", func(t *testing.T) {
		body := &brokenBody{head: sseBody("a"), err: errors.New("connection reset")}
		err := RelayStream(context.Background(), body, &collector{}, dec())
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint || e.Usage != usage || !strings.Contains(e.Message, "connection reset") {
			t.Errorf("err = %+v, want an upstream error on the endpoint carrying the decoder's usage", err)
		}
	})
	t.Run("the call was cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		body := &brokenBody{head: sseBody("a"), err: errors.New("use of closed network connection")}
		if err := RelayStream(ctx, body, &collector{}, dec()); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	})
}

func TestRelayStreamContextOverflow(t *testing.T) {
	overflow := &llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Message: "prompt is too long: 250000 tokens > 200000 maximum"}
	other := &llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Message: "messages: field required"}
	dec := &scriptedDecoder{frames: map[string]frameResult{"over": {err: overflow}, "other": {err: other}}}
	err := RelayStream(context.Background(), strings.NewReader(sseBody("over")), &collector{}, dec)
	var e *llm.Error
	if !errors.As(err, &e) || e.ProviderCode != llm.ProviderContextLengthExceeded || e.Scope != llm.ScopeRequest || e.Retryable {
		t.Errorf("overflow err = %+v, want it marked context_length_exceeded", err)
	}
	err = RelayStream(context.Background(), strings.NewReader(sseBody("other")), &collector{}, dec)
	if !errors.As(err, &e) || e.ProviderCode == llm.ProviderContextLengthExceeded {
		t.Errorf("other err = %+v, want it unmarked", err)
	}
}

func TestRelayStreamSendError(t *testing.T) {
	gone := errors.New("the client went away")
	dec := &scriptedDecoder{frames: map[string]frameResult{"a": {events: []llm.Event{progress}}}}
	err := RelayStream(context.Background(), strings.NewReader(sseBody("a")), &collector{sendErr: gone}, dec)
	if !errors.Is(err, gone) {
		t.Errorf("err = %v, want the send error", err)
	}
}

func TestRelayStreamReportsLosses(t *testing.T) {
	losses := []llm.Loss{
		{Kind: llm.LossDropped, Path: "output[0].annotations", Detail: "no equivalent"},
		{Kind: llm.LossDropped, Path: llm.LossPathCitations, Detail: "citations"},
	}
	run := func(opts ...RelayOption) string {
		var log bytes.Buffer
		old := lossLog
		lossLog = &log
		defer func() { lossLog = old }()
		dec := &scriptedDecoder{frames: map[string]frameResult{"a": {events: []llm.Event{finish}}}, losses: losses}
		if err := RelayStream(context.Background(), strings.NewReader(sseBody("a")), &collector{}, dec, opts...); err != nil {
			t.Fatal(err)
		}
		return log.String()
	}
	if got := run(); got != "" {
		t.Errorf("without ReportLosses the log holds %q", got)
	}
	both := run(ReportLosses(false))
	if !strings.Contains(both, "reply loss: dropped output[0].annotations (no equivalent)") || !strings.Contains(both, llm.LossPathCitations) {
		t.Errorf("ReportLosses(false) wrote %q, want both losses", both)
	}
	reaching := run(ReportLosses(true))
	if !strings.Contains(reaching, "output[0].annotations") || strings.Contains(reaching, llm.LossPathCitations) {
		t.Errorf("ReportLosses(true) wrote %q, want the loss the body does not make up for", reaching)
	}
}

const (
	responseCreated = `{"type":"response.created","response":{"id":"r","output":[]}}`
	responseText    = `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"m","role":"assistant","content":[]}}`
	quotaFailure    = `{"type":"error","error":{"code":429,"message":"Subscription quota exhausted"}}`
	failedResponse  = `{"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":429,"message":"Subscription quota exhausted"}}}`
)

func TestRelayStreamFailures(t *testing.T) {
	for _, c := range []struct {
		name      string
		frames    []string
		code      string
		status    int
		retryable bool
	}{
		{"a status named as a string, first", []string{`{"type":"error","error":{"code":"401","message":"Invalid API key"}}`}, llm.CodeAuth, 401, true},
		{"an error event first", []string{quotaFailure}, llm.CodeQuota, 429, true},
		{"response.failed first", []string{failedResponse}, llm.CodeQuota, 429, true},
		{"response.failed after the start, before content", []string{responseCreated, failedResponse}, llm.CodeQuota, 429, true},
		{"Anthropic overload after the start", []string{responseCreated, anthropicFailure("overloaded_error")}, llm.CodeUnavailable, 529, true},
		{"Anthropic rate limit first", []string{anthropicFailure("rate_limit_error")}, llm.CodeRateLimit, 429, true},
		{"Anthropic server error first", []string{anthropicFailure("api_error")}, llm.CodeUpstream, 500, false},
		{"a Responses error event named by its code", []string{responseCreated, `{"type":"error","code":"rate_limit_exceeded","message":"slow down"}`}, llm.CodeRateLimit, 429, true},
		{"a used-up quota named by its code", []string{`{"type":"error","code":"insufficient_quota","message":"no credit"}`}, llm.CodeQuota, 429, true},
		{"a failed response named server_error", []string{responseCreated, `{"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"server_error","message":"boom"}}}`}, llm.CodeUpstream, 500, false},
		{"a context overflow with no code", []string{`{"error":{"message":"This model's maximum context length is 8192 tokens.","code":null}}`}, llm.CodeInvalidRequest, 400, false},
		{"a named type wins over an invalid_ code", []string{`{"type":"error","error":{"type":"authentication_error","code":"invalid_key","message":"Bad key"}}`}, llm.CodeAuth, 401, true},
		{"an invalid_ code with no named status", []string{`{"type":"error","error":{"code":"invalid_prompt","message":"bad prompt"}}`}, llm.CodeInvalidRequest, 400, false},
		{"a numeric status beside the error", []string{`{"type":"error","status":503,"error":{"message":"busy"}}`}, llm.CodeUnavailable, 503, true},
		{"server_is_overloaded", []string{responseCreated, `{"type":"error","code":"server_is_overloaded","message":"busy"}`}, llm.CodeUnavailable, 503, true},
		{"slow_down", []string{`{"type":"error","error":{"code":"slow_down","message":"slow"}}`}, llm.CodeUnavailable, 503, true},
		{"usage_limit_reached", []string{`{"type":"error","error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`}, llm.CodeQuota, 429, true},
		{"an overload after a server tool started", []string{responseCreated, webSearchCall, anthropicFailure("overloaded_error")}, llm.CodeUnavailable, 529, false},
		{"an overload after progress events", []string{responseCreated, `{"type":"response.in_progress","response":{"id":"r","output":[]}}`, anthropicFailure("overloaded_error")}, llm.CodeUnavailable, 529, true},
		{"Anthropic overload after output", []string{responseCreated, responseText, anthropicFailure("overloaded_error")}, llm.CodeUnavailable, 529, false},
		{"an error event after output", []string{responseCreated, responseText, quotaFailure}, llm.CodeQuota, 429, false},
		{"no status in the error", []string{`{"type":"error","error":{"code":"overloaded","message":"busy"}}`}, llm.CodeUpstream, 502, false},
		{"a Google error frame first", []string{`{"error":{"code":429,"message":"Resource has been exhausted","status":"RESOURCE_EXHAUSTED"}}`}, llm.CodeRateLimit, 429, true},
		{"a Google error frame after output", []string{responseCreated, responseText, `{"error":{"code":429,"message":"Too many requests","status":"RESOURCE_EXHAUSTED"}}`}, llm.CodeRateLimit, 429, false},
		{"a Google error frame without a code", []string{`{"error":{"message":"internal error"}}`}, llm.CodeUpstream, 502, false},
		{"an escaped error type", []string{`{"type":"\u0065rror","\u0065rror":{"type":"overloaded_error","message":"busy"}}`}, llm.CodeUnavailable, 529, true},
		{"an escaped type key", []string{`{"typ\u0065":"error","error":{"type":"rate_limit_error","message":"slow down"}}`}, llm.CodeRateLimit, 429, true},
		{"a type key in capitals", []string{`{"TYPE":"error","error":{"type":"rate_limit_error","message":"slow down"}}`}, llm.CodeRateLimit, 429, true},
		{"a repeated type key whose last value is error", []string{`{"type":"content_block_delta","type":"error","error":{"type":"overloaded_error","message":"busy"}}`}, llm.CodeUnavailable, 529, true},
		{"an escaped response.failed", []string{`{"type":"response.f\u0061iled","response":{"error":{"code":429,"message":"Subscription quota exhausted"}}}`}, llm.CodeQuota, 429, true},
		{"an escaped Google error key", []string{`{"\u0065rror":{"code":429,"message":"Resource has been exhausted","status":"RESOURCE_EXHAUSTED"}}`}, llm.CodeRateLimit, 429, true},
		{"a repeated Google error key", []string{`{"error":{"code":500,"message":"first"},"Error":{"code":429,"message":"Resource has been exhausted","status":"RESOURCE_EXHAUSTED"}}`}, llm.CodeRateLimit, 429, true},
		{"a Google error key in capitals", []string{`{"Error":{"code":429,"message":"Resource has been exhausted","status":"RESOURCE_EXHAUSTED"}}`}, llm.CodeRateLimit, 429, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := RelayStream(context.Background(), strings.NewReader(sseBody(c.frames...)), &collector{}, openairesponses.NewStreamDecoder(), StreamFailures(StatusOptions{}))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != c.code || e.Status != c.status || e.Retryable != c.retryable {
				t.Fatalf("err = %+v, want code %s status %d retryable %v", err, c.code, c.status, c.retryable)
			}
		})
	}
	t.Run("events before the failure are not sent", func(t *testing.T) {
		out := &collector{}
		err := RelayStream(context.Background(), strings.NewReader(sseBody(responseCreated, anthropicFailure("overloaded_error"))), out, openairesponses.NewStreamDecoder(), StreamFailures(StatusOptions{}))
		if err == nil || len(out.events) != 0 {
			t.Errorf("err %v, sent %+v; want the failure alone", err, out.events)
		}
	})
	t.Run("the builder gets the failure's status and body", func(t *testing.T) {
		var got []int
		build := func(status int, body []byte) *llm.Error {
			got = append(got, status)
			return &llm.Error{Code: llm.CodeUnavailable, Status: status, Retryable: true, Message: string(body)}
		}
		err := RelayStream(context.Background(), strings.NewReader(sseBody(responseCreated, anthropicFailure("overloaded_error"))), &collector{}, openairesponses.NewStreamDecoder(), StreamFailuresAs(build))
		var e *llm.Error
		if !errors.As(err, &e) || !slices.Equal(got, []int{529}) || !e.Retryable || !strings.Contains(e.Message, "overloaded_error") {
			t.Errorf("err %+v, statuses %v; want the builder's retryable error for 529", err, got)
		}
	})
	t.Run("the decoder's usage is kept", func(t *testing.T) {
		usage := &llm.Usage{}
		dec := &scriptedDecoder{usage: usage}
		err := RelayStream(context.Background(), strings.NewReader(sseBody(quotaFailure)), &collector{}, dec, StreamFailures(StatusOptions{}))
		var e *llm.Error
		if !errors.As(err, &e) || e.Usage != usage {
			t.Errorf("err = %+v, want the decoder's usage on it", err)
		}
		if len(dec.decoded) != 0 {
			t.Errorf("the decoder saw %v, want the failure caught before it", dec.decoded)
		}
	})
	t.Run("the options reach StatusError", func(t *testing.T) {
		opts := StatusOptions{Refine: func(e *llm.Error, b StatusBody) { e.Code = llm.CodeQuota }}
		err := RelayStream(context.Background(), strings.NewReader(sseBody(quotaFailure)), &collector{}, openairesponses.NewStreamDecoder(), StreamFailures(opts))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeQuota {
			t.Errorf("err = %+v, want Refine's code", err)
		}
	})
	t.Run("frames that are not failures reach the decoder", func(t *testing.T) {
		dec := &scriptedDecoder{}
		frames := []string{`{"error":null}`, `{"error":"text"}`, `{"type":"response.output_text.delta","error":{"code":429}}`, `[DONE]`,
			`{"type":"error","type":"content_block_delta","error":{"code":429}}`, `{"type":"\u0070ing","error":{"code":429}}`}
		if err := RelayStream(context.Background(), strings.NewReader(sseBody(frames...)), &collector{}, dec, StreamFailures(StatusOptions{})); err != nil {
			t.Fatalf("err = %v, want none", err)
		}
		if len(dec.decoded) != len(frames) {
			t.Errorf("the decoder saw %q, want every frame", dec.decoded)
		}
	})
	t.Run("without the option the decoder's error is returned", func(t *testing.T) {
		err := RelayStream(context.Background(), strings.NewReader(sseBody(responseCreated, quotaFailure)), &collector{}, openairesponses.NewStreamDecoder())
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Status != 0 {
			t.Errorf("err = %+v, want the decoder's own upstream error", err)
		}
	})
}

const webSearchCall = `{"type":"response.output_item.added","output_index":0,"item":{"type":"web_search_call","id":"ws_1","status":"in_progress"}}`

func TestStartOfReply(t *testing.T) {
	for _, c := range []struct {
		ev   llm.Event
		want bool
	}{
		{llm.Event{Type: llm.EventResponseStart}, true},
		{llm.Event{Type: llm.EventNative, Raw: []byte(`{"type":"ping"}`)}, true},
		{llm.Event{Type: llm.EventNative, Raw: []byte(`{"type":"response.in_progress"}`)}, true},
		{llm.Event{Type: llm.EventNative, Raw: []byte(`{"type":"codex.rate_limits"}`)}, true},
		{llm.Event{Type: llm.EventNative, Raw: []byte(`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`)}, false},
		{llm.Event{Type: llm.EventNative, Raw: []byte(webSearchCall)}, false},
		{llm.Event{Type: llm.EventNative}, false},
		{llm.Event{Type: llm.EventTextDelta, Delta: "hi"}, false},
	} {
		if got := StartOfReply(c.ev); got != c.want {
			t.Errorf("StartOfReply(%s %s) = %v, want %v", c.ev.Type, c.ev.Raw, got, c.want)
		}
	}
}

func anthropicFailure(typ string) string {
	return `{"type":"error","error":{"type":"` + typ + `","message":"refused"}}`
}

type lockedCollector struct {
	mu     sync.Mutex
	events []llm.Event
	got    chan struct{}
}

func (c *lockedCollector) Send(ev llm.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, ev)
	select {
	case c.got <- struct{}{}:
	default:
	}
	return nil
}

func TestRelayStreamReleasesTheHeldStartInTime(t *testing.T) {
	held := startHeldFor
	startHeldFor = 50 * time.Millisecond
	t.Cleanup(func() { startHeldFor = held })
	pr, pw := io.Pipe()
	out := &lockedCollector{got: make(chan struct{}, 1)}
	done := make(chan error, 1)
	go func() {
		done <- RelayStream(context.Background(), pr, out, openairesponses.NewStreamDecoder(), StreamFailures(StatusOptions{}))
	}()
	if _, err := io.WriteString(pw, sseBody(responseCreated)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-out.got:
	case <-time.After(5 * time.Second):
		t.Fatal("the held start was not sent once the hold's time was up")
	}
	if _, err := io.WriteString(pw, sseBody(anthropicFailure("overloaded_error"))); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	var e *llm.Error
	if err := <-done; !errors.As(err, &e) || e.Code != llm.CodeUnavailable || e.Retryable {
		t.Errorf("err %+v; want the overload, not retryable, since the start already went out", err)
	}
}

func FuzzStreamFailureSkipsOnlyFramesThatAreNotFailures(f *testing.F) {
	for _, s := range []string{
		quotaFailure, failedResponse, responseCreated, anthropicFailure("overloaded_error"), `[DONE]`, `{"error":null}`, `{"error":{"code":1}}`,
		`{"type":"\u0065rror"}`, `{"typ\u0065":"error"}`, `{"TYPE":"error"}`, `{"type":"ping","type":"error"}`, `{"\u0065rror":{}}`, `{"type":null,"error":{}}`, `{"error":1,"error":{}}`,
		`{"type":"response.failed","response":{"error":{"code":429}}}`, `{"type":"","error":{}}`, `{"type":1}`, `{"t":"error"}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if mayBeFailure(data) {
			return
		}
		if status, body := parsedFailure(data); body != nil {
			t.Errorf("%q skipped, but it is a failure (status %d)", data, status)
		}
	})
}
