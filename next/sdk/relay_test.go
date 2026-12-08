package sdk

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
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
		{"response.failed after the start", []string{responseCreated, failedResponse}, llm.CodeQuota, 429, false},
		{"an error event after output", []string{responseCreated, responseText, quotaFailure}, llm.CodeQuota, 429, false},
		{"no status in the error", []string{`{"type":"error","error":{"code":"overloaded","message":"busy"}}`}, llm.CodeUpstream, 502, false},
		{"a Google error frame first", []string{`{"error":{"code":429,"message":"Resource has been exhausted","status":"RESOURCE_EXHAUSTED"}}`}, llm.CodeRateLimit, 429, true},
		{"a Google error frame after output", []string{responseCreated, responseText, `{"error":{"code":429,"message":"Too many requests","status":"RESOURCE_EXHAUSTED"}}`}, llm.CodeRateLimit, 429, false},
		{"a Google error frame without a code", []string{`{"error":{"message":"internal error"}}`}, llm.CodeUpstream, 502, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := RelayStream(context.Background(), strings.NewReader(sseBody(c.frames...)), &collector{}, openairesponses.NewStreamDecoder(), StreamFailures(StatusOptions{}))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != c.code || e.Status != c.status || e.Retryable != c.retryable {
				t.Fatalf("err = %+v, want code %s status %d retryable %v", err, c.code, c.status, c.retryable)
			}
		})
	}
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
		frames := []string{`{"error":null}`, `{"error":"text"}`, `{"type":"response.output_text.delta","error":{"code":429}}`, `[DONE]`}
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
